// The TS model must reproduce the JS model's numbers over the frozen snapshot exactly (golden captured from model.js
// and main.js's bestPair into backend/testdata/headlines.json), and the README headline figures.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { pathToFileURL } from 'node:url';
import { analyze, bestPair, floors, leadProgram, programName } from '../src/model';
import { isSnapshot } from '../src/types';
import type { Snapshot } from '../src/types';

interface Golden {
  snapshot: string;
  results: {
    cohort: string; floor: number; mints: number; baseline: number; none: number; depth: number[]; incomplete: number;
    lead: string | null; leadName: string | null; singleLost: number; singleLive: number;
    pair: { ids: string[]; lost: number } | null;
    programs: { id: string; name: string; mints: number; sole: number }[];
    rows: { mint: string; status: string; programs: number; incomplete: boolean; affected: boolean }[];
  }[];
}

const root = pathToFileURL(process.cwd() + '/'); // run from the repository root (npm test)
const golden = JSON.parse(readFileSync(new URL('backend/testdata/headlines.json', root), 'utf8')) as Golden;
const raw: unknown = JSON.parse(readFileSync(new URL('public/data/' + golden.snapshot + '.json', root), 'utf8'));
if (!isSnapshot(raw)) throw new Error('not a schema 2 snapshot');
const data: Snapshot = raw;

test('TS model equals the JS model golden at every floor and cohort', () => {
  assert.equal(golden.results.length, floors.length * data.cohorts.length);
  for (const want of golden.results) {
    const base = analyze(data, want.cohort, want.floor, []);
    const lead = leadProgram(data, want.cohort, want.floor);
    const single = lead ? analyze(data, want.cohort, want.floor, [lead]) : base;
    const pair = bestPair(data, want.cohort, want.floor, base.programs);
    assert.deepEqual({
      cohort: want.cohort, floor: want.floor, mints: base.cohort.mints.length, baseline: base.baseline, none: base.none,
      depth: base.depth, incomplete: base.incomplete, lead, leadName: lead ? programName(data, lead) : null,
      singleLost: single.lost, singleLive: single.live, pair: pair && { ids: pair.ids, lost: pair.lost },
      programs: base.programs.map(p => ({ id: p.id, name: p.name, mints: p.mints, sole: p.sole })),
      rows: single.rows.map(r => ({ mint: r.token.mint, status: r.status, programs: r.groups.size, incomplete: r.incomplete, affected: r.affected })),
    }, want);
  }
});

test('README headline numbers', () => {
  const at = (cohort: string, floor: number) => {
    const base = analyze(data, cohort, floor, []);
    const lead = leadProgram(data, cohort, floor) as string;
    const single = analyze(data, cohort, floor, [lead]);
    const pair = bestPair(data, cohort, floor, base.programs);
    const pct = (n: number) => Math.round(100 * n / base.baseline);
    return { lead: programName(data, lead), single: single.lost + '/' + base.baseline, pair: pair && pair.lost + '/' + base.baseline,
      pairNames: pair?.ids.map(p => programName(data, p)).sort(), singleProgram: pct(base.depth[0]), threePlus: pct(base.depth[2]) };
  };
  const fresh = at('fresh', 1000), trending = at('trending', 1000), listed = at('listed', 1000);
  assert.equal(fresh.lead, 'Pump.fun bonding curve'); assert.equal(fresh.single, '17/40'); assert.equal(fresh.pair, '31/40');
  assert.deepEqual(fresh.pairNames, ['Pump.fun bonding curve', 'PumpSwap AMM']);
  assert.equal(trending.lead, 'PumpSwap AMM'); assert.equal(trending.single, '6/50'); assert.equal(trending.pair, '14/50');
  assert.deepEqual(trending.pairNames, ['Meteora DLMM', 'PumpSwap AMM']);
  assert.equal(listed.lead, 'PumpSwap AMM'); assert.equal(listed.single, '21/64'); assert.equal(listed.pair, '39/64');
  assert.deepEqual(listed.pairNames, ['PumpSwap AMM', 'Raydium AMM v4']);
  assert.equal(fresh.singleProgram, 90); assert.equal(trending.singleProgram, 18); assert.equal(listed.singleProgram, 83);
  assert.equal(trending.threePlus, 62);
  const l100 = at('listed', 100), l10k = at('listed', 10000);
  assert.equal(l100.lead, 'Raydium AMM v4'); assert.equal(l100.single, '29/85');
  assert.equal(l10k.lead, 'PumpSwap AMM'); assert.equal(l10k.single, '14/23');
  assert.equal(Object.keys(data.tokens).length, 206); assert.equal(Object.keys(data.pools).length, 5774); assert.equal(data.programs.length, 21);
});
