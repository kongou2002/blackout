// Pure analysis over a frozen snapshot (schema 2). Used by the site and its tests; backend/internal/model is the Go
// port of the same rules.
import type { Excluded, Pool, Snapshot, Token, Cohort, Program } from './types';

export const floors = [100, 1000, 10000];
export const defaultFloor = 1000;

// Public, well-known Solana program ids. Used only to name a verified owner program; programs not listed here
// are named after the most common CoinGecko DEX label among their pools.
export const KNOWN_PROGRAMS: Record<string, string> = {
  '6EF8rrecthR5Dkzon8Nwu78hRvfCKubJ14M5uBEwF6P': 'Pump.fun bonding curve',
  'pAMMBay6oceH9fJKBRHGP5D4bD4sWpmSwMn52FMfXEA': 'PumpSwap AMM',
  'LanMV9sAd7wArD4vJFi2qDdfnVhFxYSUg6eADduJ3uj': 'Raydium LaunchLab',
  '675kPX9MHTjS2zt1qfr1NYHuzeLXfQM9H24wFSUt1Mp8': 'Raydium AMM v4',
  'CPMMoo8L3F4NbTegBCKVNunggL7H1ZpdTHKxQB5qKP1C': 'Raydium CPMM',
  'CAMMCzo5YL8w4VFF8KVHrK22GGUsp5VTaW7grrKgrWqK': 'Raydium CLMM',
  'whirLbMiicVdio4qvUfM5KAg6Ct8VwpYzGff3uctyCc': 'Orca Whirlpools',
  'LBUZKhRxPF3XUpBCjp4YzTKgLccjZhTSDM9YuVaPwxo': 'Meteora DLMM',
  'Eo7WjKq67rjJQSZxS6z3YkapzY3eMj6Xy8X5EQVn5UaB': 'Meteora DAMM v1',
  'cpamdpZCGKUy5JxQXB4dcpGPiikHawvSWAd6mEn1sGG': 'Meteora DAMM v2',
  'dbcij3LWUppWqq96dh6gJWwBifmcGfLSB5D4DuSMaqN': 'Meteora DBC',
};

export type Status = 'lost' | 'live' | 'none';
export type ActivePool = Pool & { usd: number };

export interface Row {
  token: Token;
  groups: Map<string, ActivePool[]>;
  excluded: Excluded[];
  status: Status;
  incomplete: boolean;
  affected: boolean;
}

export interface ProgramStat extends Program {
  mints: number;
  sole: number;
}

export interface Result {
  cohort: Cohort;
  rows: Row[];
  baseline: number;
  programs: ProgramStat[];
  lost: number;
  live: number;
  none: number;
  depth: [number, number, number];
  incomplete: number;
}

// Sum of hourly USD volume over the completed 24-hour window.
export function volume(pool: Pool): number {
  return (pool.candles ?? []).reduce((sum, row) => sum + row[1], 0);
}
export function tradedHours(pool: Pool): number {
  return (pool.candles ?? []).filter(row => row[1] > 0).length;
}

// Why a sampled pool does not count as a venue for this mint (null = it can count, subject to the floor).
export function exclusion(pool: Pool, mint: string): string | null {
  if (pool.error) return pool.error;
  if (!pool.links?.[mint]) return 'Mint not linked to pool account on chain';
  return null;
}

export function cohortOf(snapshot: Snapshot, cohortId: string | null): Cohort {
  return snapshot.cohorts.find(cohort => cohort.id === cohortId) ?? snapshot.cohorts[0];
}

// off: program ids switched off. Activity rule: a pool is an active venue for a mint when its owner program is a
// verified executable, the mint is linked to the pool on chain, and its summed hourly USD volume over the 24
// completed hours is at least `floor`.
export function analyze(snapshot: Snapshot, cohortId: string | null, floor: number, off: string[] = []): Result {
  const cohort = cohortOf(snapshot, cohortId);
  const offSet = new Set(off);
  const programs = new Map<string, ProgramStat>(snapshot.programs.map(program =>
    [program.id, { ...program, name: programName(snapshot, program.id), mints: 0, sole: 0 }]));
  const rows: Row[] = cohort.mints.map(mint => {
    const token = snapshot.tokens[mint];
    const groups = new Map<string, ActivePool[]>();
    const excluded: Excluded[] = [...(token.excluded ?? [])];
    for (const address of token.pools ?? []) {
      const pool = snapshot.pools[address];
      const reason = exclusion(pool, mint);
      if (reason) { excluded.push({ address, reason }); continue; }
      const usd = volume(pool);
      if (usd < floor) continue;
      const owner = pool.owner as string; // set for every pool without an error
      const group = groups.get(owner) ?? [];
      group.push({ ...pool, usd });
      groups.set(owner, group);
    }
    for (const owner of groups.keys()) {
      const program = programs.get(owner);
      if (!program) throw new Error('Pool owner is not a verified program: ' + owner);
      program.mints++;
      if (groups.size === 1) program.sole++;
    }
    const remaining = [...groups.keys()].filter(owner => !offSet.has(owner)).length;
    const status: Status = groups.size === 0 ? 'none' : remaining === 0 ? 'lost' : 'live';
    const incomplete = Boolean(token.error || token.truncated || excluded.length);
    return { token, groups, excluded, status, incomplete, affected: [...groups.keys()].some(owner => offSet.has(owner)) };
  });
  const count = (status: Status) => rows.filter(row => row.status === status).length;
  const baseline = rows.length - count('none');
  return {
    cohort, rows, baseline,
    programs: [...programs.values()].filter(p => p.mints > 0 || offSet.has(p.id))
      .sort((a, b) => b.mints - a.mints || a.name.localeCompare(b.name) || a.id.localeCompare(b.id)),
    lost: count('lost'), live: count('live'), none: count('none'),
    depth: [1, 2, 3].map(n => rows.filter(row => n === 3 ? row.groups.size >= 3 : row.groups.size === n).length) as [number, number, number],
    incomplete: rows.filter(row => row.incomplete).length,
  };
}

// The single program whose removal darkens the most mints in this cohort at this floor.
export function leadProgram(snapshot: Snapshot, cohortId: string | null, floor: number): string | null {
  const result = analyze(snapshot, cohortId, floor, []);
  return [...result.programs].sort((a, b) => b.sole - a.sole || b.mints - a.mints)[0]?.id ?? null;
}

export interface Pair {
  ids: [string, string];
  lost: number;
}

// The two programs (among the eight with the most mints) whose joint removal darkens the most mints.
export function bestPair(snapshot: Snapshot, cohortId: string, floor: number, programs: ProgramStat[]): Pair | null {
  let best: Pair | null = null;
  const top = programs.slice(0, 8);
  for (let i = 0; i < top.length; i++) for (let j = i + 1; j < top.length; j++) {
    const r = analyze(snapshot, cohortId, floor, [top[i].id, top[j].id]);
    if (!best || r.lost > best.lost) best = { ids: [top[i].id, top[j].id], lost: r.lost };
  }
  return best;
}

export function programName(snapshot: Snapshot, id: string): string {
  return KNOWN_PROGRAMS[id] ?? snapshot.programs.find(program => program.id === id)?.name ?? id;
}
