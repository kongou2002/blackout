// Builds a synthetic "pre-deepen" snapshot for the --deepen parity scenario: every mint that read deeper pages is
// reset to page 1 (pagesRead 1, truncated true) and the pools first seen on pages 2–3 are removed, as in a snapshot
// taken before deeper discovery existed.
import { readFileSync, writeFileSync } from 'node:fs';
const [input, output] = process.argv.slice(2);
const s = JSON.parse(readFileSync(input, 'utf8'));
const deepPools = new Set(Object.values(s.pools).filter(p => p.page > 1).map(p => p.address));
for (const a of deepPools) delete s.pools[a];
for (const t of Object.values(s.tokens)) {
  if (t.pagesRead > 1) { t.pagesRead = 1; t.truncated = true; }
  if (t.pools) t.pools = t.pools.filter(a => !deepPools.has(a));
}
s.id = s.id + '-page1';
writeFileSync(output, JSON.stringify(s) + '\n');
console.log('removed', deepPools.size, 'deeper-page pools');
