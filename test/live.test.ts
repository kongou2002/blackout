// Live mode: where the page's snapshot comes from (live API, bundled frozen snapshot, archive) and the fallbacks.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { ageText, FROZEN_ID, load } from '../src/live';
import type { Deps } from '../src/live';
import { analyze, leadProgram } from '../src/model';

const root = process.cwd();
const frozen: unknown = JSON.parse(readFileSync(root + '/public/data/' + FROZEN_ID + '.json', 'utf8'));
const LIVE_ID = '2026-12-13-05h-0123abcd';
const live = { ...(frozen as object), id: LIVE_ID, capturedAt: '2026-12-13T05:04:00.000Z' };
const OLD_ID = '2026-12-12-23h-89abcdef';

function deps(routes: Record<string, unknown>, log: string[] = []): Deps {
  return {
    bundled: '/data/',
    api: 'https://api.example/blackout/',
    fetchJSON: async (url: string) => {
      log.push(url);
      if (!(url in routes)) throw new Error('HTTP 404 ' + url);
      return routes[url];
    },
  };
}
const bundled = { '/data/latest.json': { id: FROZEN_ID }, ['/data/' + FROZEN_ID + '.json']: frozen };
const apiUp = {
  'https://api.example/blackout/latest.json': { id: LIVE_ID, kind: 'light', capturedAt: '2026-12-13T05:04:00.000Z', frozen: FROZEN_ID },
  ['https://api.example/blackout/snapshots/' + LIVE_ID + '.json']: live,
  ['https://api.example/blackout/snapshots/' + OLD_ID + '.json']: { ...live, id: OLD_ID },
};

test('default and ?snapshot=live load the API latest', async () => {
  for (const request of [null, 'live']) {
    const got = await load(request, deps({ ...bundled, ...apiUp }));
    assert.equal(got.mode, 'live');
    assert.equal(got.id, LIVE_ID);
    assert.equal(got.url, 'https://api.example/blackout/snapshots/' + LIVE_ID + '.json');
    assert.equal(got.notice, undefined);
    assert.equal(got.live?.kind, 'light');
  }
});

test('API down: falls back to the bundled frozen snapshot with a notice', async () => {
  const got = await load(null, deps(bundled));
  assert.equal(got.mode, 'snapshot');
  assert.equal(got.id, FROZEN_ID);
  assert.match(got.notice ?? '', /unreachable/);
  // A broken API answer (HTML error page, wrong schema) is treated the same way.
  const broken = await load('live', deps({ ...bundled, 'https://api.example/blackout/latest.json': { id: LIVE_ID },
    ['https://api.example/blackout/snapshots/' + LIVE_ID + '.json']: { schema: 1 } }));
  assert.equal(broken.id, FROZEN_ID);
  assert.match(broken.notice ?? '', /unreachable/);
});

test('the frozen snapshot loads from the bundle without touching the API and reproduces the video numbers', async () => {
  const log: string[] = [];
  const got = await load(FROZEN_ID, deps(bundled, log));
  assert.deepEqual(log, ['/data/' + FROZEN_ID + '.json']);
  assert.equal(got.mode, 'snapshot');
  assert.equal(got.notice, undefined);
  const r = analyze(got.data, 'fresh', 1000, [leadProgram(got.data, 'fresh', 1000) as string]);
  assert.equal(r.lost + '/' + r.baseline, '17/40');
});

test('an archived id loads from the API; a pruned one falls back with a notice', async () => {
  const old = await load(OLD_ID, deps({ ...bundled, ...apiUp }));
  assert.equal(old.id, OLD_ID);
  assert.equal(old.mode, 'snapshot');
  const pruned = await load('2026-12-01-00h-00000000', deps({ ...bundled, ...apiUp }));
  assert.equal(pruned.id, LIVE_ID);
  assert.match(pruned.notice ?? '', /no longer available; showing the live data/);
  const offline = await load('2026-12-01-00h-00000000', deps(bundled));
  assert.equal(offline.id, FROZEN_ID);
  assert.match(offline.notice ?? '', /frozen snapshot/);
});

test('a malformed ?snapshot= value is ignored (live)', async () => {
  const log: string[] = [];
  const got = await load('../../etc/passwd', deps({ ...bundled, ...apiUp }, log));
  assert.equal(got.id, LIVE_ID);
  assert.ok(log.every(url => !url.includes('passwd')));
});

test('age text', () => {
  const t = Date.parse('2026-12-13T05:00:00Z');
  assert.equal(ageText('2026-12-13T05:00:00Z', t + 20_000), 'just now');
  assert.equal(ageText('2026-12-13T05:00:00Z', t + 23 * 60_000), '23 min ago');
  assert.equal(ageText('2026-12-13T05:00:00Z', t + 5 * 3600_000 + 59 * 60_000), '5 h ago');
  assert.equal(ageText('2026-12-13T05:00:00Z', t + 72 * 3600_000), '3 days ago');
  assert.equal(ageText('not a date', t), '');
});
