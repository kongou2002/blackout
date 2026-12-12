// Recording shim for the JS collector (golden-fixture capture for the Go port).
// Loaded with `node --import ./parity/shim.mjs`. PARITY_MODE=record|replay, PARITY_FILE=<recording.json>.
//   record: real network; every final response (after the shim's own 429/5xx retries) is stored by
//           method + URL + exact request body. Headers (and so the CoinGecko key) are never stored.
//   replay: no network; responses are served from the recording (in order per key, last one repeats),
//           anything not recorded gets HTTP 404 (a permanent error for the collector).
// Both modes freeze the clock (Date.now / new Date()) at the recording's `now`; replay also runs all timers
// with zero delay so the collector's politeness sleeps do not slow the replay down.
import { appendFileSync, readFileSync, writeFileSync } from 'node:fs';
import { gunzipSync } from 'node:zlib';

const mode = process.env.PARITY_MODE;
const file = process.env.PARITY_FILE;
if (!['record', 'replay'].includes(mode) || !file) throw new Error('Set PARITY_MODE=record|replay and PARITY_FILE');

const read = f => f.endsWith('.gz') ? gunzipSync(readFileSync(f)).toString('utf8') : readFileSync(f, 'utf8');
const recording = mode === 'replay' ? JSON.parse(read(file)) : { now: Date.now(), entries: [] };
const NOW = recording.now;
const RealDate = Date;
class FrozenDate extends RealDate {
  constructor(...args) { if (args.length) super(...args); else super(NOW); }
  static now() { return NOW; }
}
globalThis.Date = FrozenDate;

const keyOf = (method, url, body) => method + ' ' + url + ' ' + (body ?? '');
const realFetch = globalThis.fetch;

if (mode === 'record') {
  const realSleep = ms => new Promise(r => setTimeout(r, ms));
  globalThis.fetch = async (input, options = {}) => {
    const url = String(input);
    const method = options.method || 'GET';
    const body = options.body ?? null;
    let response, text;
    for (let attempt = 0; ; attempt++) {
      try {
        response = await realFetch(url, { method, headers: options.headers, body, signal: AbortSignal.timeout(90000) });
        text = await response.text();
        if ((response.status === 429 || response.status >= 500) && attempt < 8) {
          await realSleep(Math.max(2000 * 2 ** attempt, 1000 * (Number(response.headers.get('retry-after')) || 0)));
          continue;
        }
        break;
      } catch (error) {
        if (attempt >= 8) throw error;
        await realSleep(2000 * 2 ** attempt);
      }
    }
    recording.entries.push({ method, url, body, status: response.status, text });
    return new Response(text, { status: response.status, headers: { 'content-type': 'application/json' } });
  };
  process.on('exit', () => writeFileSync(file, JSON.stringify(recording)));
} else {
  const queues = new Map();
  for (const entry of recording.entries) {
    const key = keyOf(entry.method, entry.url, entry.body);
    queues.set(key, [...(queues.get(key) ?? []), entry]);
  }
  const served = new Map();
  globalThis.fetch = async (input, options = {}) => {
    const key = keyOf(options.method || 'GET', String(input), options.body ?? null);
    const queue = queues.get(key);
    if (!queue) {
      if (process.env.PARITY_UNMATCHED) appendFileSync(process.env.PARITY_UNMATCHED, JSON.stringify({ method: options.method || 'GET', url: String(input), body: options.body ?? null }) + '\n');
      return new Response('not recorded', { status: 404 });
    }
    const n = served.get(key) ?? 0;
    served.set(key, n + 1);
    const entry = queue[Math.min(n, queue.length - 1)];
    return new Response(entry.text, { status: entry.status, headers: { 'content-type': 'application/json' } });
  };
  const realSetTimeout = globalThis.setTimeout;
  globalThis.setTimeout = (fn, _ms, ...args) => realSetTimeout(fn, 0, ...args);
}
