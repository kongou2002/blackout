// Golden headline numbers from the JS model (model.js + main.js bestPair) over a snapshot, for the TS and Go ports.
// Usage: node parity/headlines.mjs public/data/<id>.json > backend/testdata/headlines.json
import { readFileSync } from 'node:fs';
import { analyze, floors, leadProgram, programName } from '../model.js';

const data = JSON.parse(readFileSync(process.argv[2], 'utf8'));
// Copied verbatim from main.js (bestPair), with `data` and `floor` passed in.
function bestPair(cohort, programs, floor) {
  let best = null;
  const top = programs.slice(0, 8);
  for (let i = 0; i < top.length; i++) for (let j = i + 1; j < top.length; j++) {
    const r = analyze(data, cohort, floor, [top[i].id, top[j].id]);
    if (!best || r.lost > best.lost) best = { ids: [top[i].id, top[j].id], lost: r.lost };
  }
  return best;
}
const out = { snapshot: data.id, results: [] };
for (const floor of floors) {
  for (const c of data.cohorts) {
    const base = analyze(data, c.id, floor, []);
    const lead = leadProgram(data, c.id, floor);
    const single = lead ? analyze(data, c.id, floor, [lead]) : base;
    const pair = bestPair(c.id, base.programs, floor);
    out.results.push({
      cohort: c.id, floor, mints: c.mints.length, baseline: base.baseline, none: base.none, depth: base.depth,
      incomplete: base.incomplete,
      lead, leadName: lead ? programName(data, lead) : null, singleLost: single.lost, singleLive: single.live,
      pair: pair && { ids: pair.ids, lost: pair.lost },
      programs: base.programs.map(p => ({ id: p.id, name: p.name, mints: p.mints, sole: p.sole })),
      rows: single.rows.map(r => ({ mint: r.token.mint, status: r.status, programs: r.groups.size, incomplete: r.incomplete, affected: r.affected })),
    });
  }
}
process.stdout.write(JSON.stringify(out, null, 1) + '\n');
