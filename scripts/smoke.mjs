// Smoke test: validates the frozen dataset, recomputes the headline numbers, checks no secret ships,
// and (with --live) re-reads a sample of pool accounts on Solana mainnet with getAccountInfo.
//   npm test            offline checks
//   npm test -- --live  plus live on-chain owner re-verification (read-only)
import { readFile, readdir } from 'node:fs/promises';
import { existsSync } from 'node:fs';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { analyze, floors, leadProgram, programName, volume } from '../model.js';

const root = new URL('../', import.meta.url);
let failures = 0;
const check = (ok, label) => { console.log((ok ? 'PASS ' : 'FAIL ') + label); if (!ok) failures++; };

const { id } = JSON.parse(await readFile(new URL('public/data/latest.json', root), 'utf8'));
const data = JSON.parse(await readFile(new URL('public/data/' + id + '.json', root), 'utf8'));
console.log('Snapshot', id, '· window', new Date(data.start * 1000).toISOString(), '→', new Date(data.end * 1000).toISOString());

check(data.schema === 2, 'schema 2');
check(data.genesis === '5eykt4UsFv8P8NJdTREpY1vzqKqZKvdpKuc147dw2N9d', 'snapshot was verified against Solana mainnet genesis');
check(data.end - data.start === 86400 && data.end % 3600 === 0, 'window is 24 completed UTC hours');
const programIds = new Set(data.programs.map(p => p.id));
const pools = Object.values(data.pools);
const usable = pools.filter(p => !p.error);
check(usable.every(p => programIds.has(p.owner)), 'every usable pool has a verified executable owner program');
check(usable.every(p => p.candles.every(([t]) => t >= data.start && t < data.end && t % 3600 === 0)), 'all candles inside the completed window');
check(usable.every(p => p.candles.length <= 24 && new Set(p.candles.map(c => c[0])).size === p.candles.length), 'at most 24 unique hourly candles per pool');
check(data.cohorts.every(c => c.mints.every(m => data.tokens[m])), 'every cohort mint has a token record');
const linked = usable.filter(p => Object.keys(p.links).length > 0).length;
console.log('  pools', pools.length, '· usable', usable.length, '· with an on-chain mint link', linked, '· excluded', pools.length - usable.length);

for (const floor of floors) {
  for (const c of data.cohorts) {
    const lead = leadProgram(data, c.id, floor);
    const r = analyze(data, c.id, floor, lead ? [lead] : []);
    const base = analyze(data, c.id, floor, []);
    check(base.lost === 0 && r.lost + r.live === r.baseline && r.baseline + r.none === c.mints.length, `${c.id} @ $${floor} accounting is consistent`);
    console.log(`  ${c.title} @ $${floor}: baseline ${r.baseline}/${c.mints.length}, single-program ${base.depth[0]}, ` +
      `switch off ${lead ? programName(data, lead) : '-'} -> ${r.lost} of ${r.baseline} go dark`);
  }
}
// A switched-off mint must have had every active pool on the switched-off program.
{
  const c = data.cohorts[0];
  const lead = leadProgram(data, c.id, 1000);
  const r = analyze(data, c.id, 1000, [lead]);
  const ok = r.rows.filter(row => row.status === 'lost').every(row => (row.token.pools ?? []).every(a => {
    const p = data.pools[a];
    return p.error || !p.links?.[row.token.mint] || volume(p) < 1000 || p.owner === lead;
  }));
  check(ok, 'every dark mint has no active pool outside the switched-off program');
}

// No secret in shipped files.
const env = existsSync(new URL('.env', root)) ? await readFile(new URL('.env', root), 'utf8') : '';
const secret = env.match(/^COINGECKO_PRO_API_KEY=(.+)$/m)?.[1]?.trim();
async function scan(dir) {
  const path = fileURLToPath(dir);
  if (!existsSync(path)) return true;
  for (const entry of await readdir(path, { withFileTypes: true, recursive: true })) {
    if (!entry.isFile()) continue;
    const text = await readFile(join(entry.parentPath ?? entry.path, entry.name), 'utf8').catch(() => '');
    if (secret && text.includes(secret)) return false;
    if (/x-cg-pro-api-key/.test(text)) return false;
  }
  return true;
}
check(await scan(new URL('public/', root)) && await scan(new URL('dist/', root)), 'no CoinGecko key or key header in public/ or dist/');

if (process.argv.includes('--live')) {
  const rpcUrl = process.env.SOLANA_RPC_URL || 'https://api.mainnet-beta.solana.com';
  const sample = data.cohorts.flatMap(c => c.mints.slice(0, 3)).flatMap(m => (data.tokens[m].pools ?? []).slice(0, 1)).filter(a => !data.pools[a].error);
  let same = 0;
  for (const address of sample) {
    const response = await fetch(rpcUrl, { method: 'POST', headers: { 'content-type': 'application/json' },
      body: JSON.stringify({ jsonrpc: '2.0', id: 1, method: 'getAccountInfo', params: [address, { encoding: 'base64', dataSlice: { offset: 0, length: 0 }, commitment: 'finalized' }] }) });
    const owner = (await response.json()).result?.value?.owner ?? 'closed';
    const expected = data.pools[address].owner;
    if (owner === expected) same++;
    console.log('  live getAccountInfo', address, owner === expected ? 'owner unchanged' : 'owner now ' + owner, '(' + programName(data, expected) + ')');
    await new Promise(r => setTimeout(r, 300));
  }
  check(same >= Math.ceil(sample.length * 0.8), `live owner re-verification ${same}/${sample.length}`);
}
console.log(failures ? failures + ' check(s) failed' : 'All checks passed');
process.exit(failures ? 1 : 0);
