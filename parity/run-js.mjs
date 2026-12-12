// Runs the unmodified-logic JS collector (scripts/refresh.mjs) in an isolated copy of the repo layout so it can
// never touch public/data/. Two documented, assert-applied patches make a bounded, deterministic run:
//   1. mapLimited uses 1 worker instead of 5 (completion order = item order; the Go port merges in item order).
//   2. PARITY_MAX_MINTS=N keeps the first N mints of each cohort (and only their tokens) right after the cohorts
//      are built. The Go collector's -max-mints flag applies the same rule at the same point.
// Usage: node parity/run-js.mjs <record|replay> <recording.json> <workdir> [max-mints] [-- refresh args...]
import { mkdirSync, readFileSync, writeFileSync, symlinkSync, existsSync, rmSync } from 'node:fs';
import { spawnSync } from 'node:child_process';
import { resolve, join } from 'node:path';

const [mode, recordingArg, workArg, maxArg, ...rest] = process.argv.slice(2);
const repo = resolve(new URL('..', import.meta.url).pathname);
const work = resolve(workArg);
const recording = resolve(recordingArg);
const refreshArgs = rest[0] === '--' ? rest.slice(1) : rest;
rmSync(work, { recursive: true, force: true });
mkdirSync(join(work, 'scripts'), { recursive: true });
mkdirSync(join(work, 'public/data'), { recursive: true });
if (!existsSync(join(work, 'node_modules'))) symlinkSync(join(repo, 'node_modules'), join(work, 'node_modules'));
writeFileSync(join(work, 'model.js'), readFileSync(join(repo, 'model.js')));
let source = readFileSync(join(repo, 'scripts/refresh.mjs'), 'utf8');
const patch = (from, to) => {
  const parts = source.split(from);
  if (parts.length !== 2) throw new Error('Patch anchor not found exactly once: ' + from);
  source = parts.join(to);
};
patch('Array.from({ length: 5 }, async', 'Array.from({ length: 1 }, async');
patch("for (const cohort of cohorts) console.log('Cohort'",
  "if (!deepen && process.env.PARITY_MAX_MINTS) {\n" +
  "  const n = Number(process.env.PARITY_MAX_MINTS);\n" +
  "  for (const c of cohorts) { c.mints = c.mints.slice(0, n); if (c.source) c.source = c.source.filter(s => c.mints.includes(s.mint)); }\n" +
  "  const keep = new Set(cohorts.flatMap(c => c.mints));\n" +
  "  for (const m of [...tokens.keys()]) if (!keep.has(m)) tokens.delete(m);\n" +
  "}\n" +
  "for (const cohort of cohorts) console.log('Cohort'");
writeFileSync(join(work, 'scripts/refresh.mjs'), source);
const env = { ...process.env, PARITY_MODE: mode, PARITY_FILE: recording };
if (maxArg && maxArg !== '0') env.PARITY_MAX_MINTS = maxArg;
if (mode === 'replay') env.COINGECKO_PRO_API_KEY = 'replay-key-not-used';
const nodeArgs = ['--import', join(repo, 'parity/shim.mjs')];
if (mode === 'record') nodeArgs.unshift('--env-file=' + join(repo, '.env'));
const run = spawnSync(process.execPath, [...nodeArgs, join(work, 'scripts/refresh.mjs'), ...refreshArgs.map(a => a.startsWith('-') ? a : resolve(a))], { cwd: work, env, stdio: 'inherit' });
process.exit(run.status ?? 1);
