// Shrinks a recording without changing what the collector does with it: /coins/list keeps only the coins that
// appear in the recorded /coins/markets response (the collector only looks those ids up).
import { readFileSync, writeFileSync } from 'node:fs';
const [file] = process.argv.slice(2);
const rec = JSON.parse(readFileSync(file, 'utf8'));
const markets = rec.entries.find(e => e.url.includes('/coins/markets?'));
const list = rec.entries.find(e => e.url.includes('/coins/list?'));
if (markets && list) {
  const ids = new Set(JSON.parse(markets.text).map(c => c.id));
  const before = JSON.parse(list.text);
  list.text = JSON.stringify(before.filter(c => ids.has(c.id)));
  console.log('coins/list', before.length, '->', JSON.parse(list.text).length);
}
writeFileSync(file, JSON.stringify(rec));
