// For the negative-control recording only: answers getMultipleAccounts batches whose composition changed (because
// an injected failure removed pools) from the per-account values recorded in the original batches, so the run can
// reach its later error paths. Reads the unmatched requests logged by the shim (PARITY_UNMATCHED).
import { readFileSync, writeFileSync, existsSync } from 'node:fs';
const [recFile, unmatchedFile] = process.argv.slice(2);
const rec = JSON.parse(readFileSync(recFile, 'utf8'));
const index = new Map();
for (const e of rec.entries) {
  if (!e.body?.includes('getMultipleAccounts')) continue;
  const req = JSON.parse(e.body), res = JSON.parse(e.text);
  const slice = req.params[1].dataSlice ? 'noData' : 'data';
  req.params[0].forEach((k, i) => index.set(slice + ' ' + k, { value: res.result.value[i], slot: res.result.context.slot }));
}
let added = 0;
const lines = existsSync(unmatchedFile) ? readFileSync(unmatchedFile, 'utf8').trim().split('\n').filter(Boolean) : [];
for (const line of lines) {
  const u = JSON.parse(line);
  if (!u.body?.includes('getMultipleAccounts')) { console.log('not synthesised:', u.url); continue; }
  if (rec.entries.some(e => e.method === u.method && e.url === u.url && e.body === u.body)) continue;
  const req = JSON.parse(u.body);
  const slice = req.params[1].dataSlice ? 'noData' : 'data';
  const found = req.params[0].map(k => index.get(slice + ' ' + k));
  if (found.some(f => !f)) throw new Error('account not in the original recording');
  const text = JSON.stringify({ jsonrpc: '2.0', result: { context: { slot: found[0].slot }, value: found.map(f => f.value) }, id: 1 });
  rec.entries.push({ method: u.method, url: u.url, body: u.body, status: 200, text });
  added++;
}
writeFileSync(recFile, JSON.stringify(rec));
console.log('synthesised', added, 'getMultipleAccounts responses');
