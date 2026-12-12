// The dataset written by the Go collector (backend/cmd/refresh), schema 2. Mirrors backend/internal/model.Snapshot.

export interface Snapshot {
  id: string;
  schema: 2;
  capturedAt: string;
  start: number;
  end: number;
  genesis: string;
  calls: { coingecko: number; rpc: number };
  deepenedAt?: string;
  deepenedFrom?: string;
  /** Present on light refreshes (blackoutd): hourly candles re-read for the base snapshot's active pools. */
  refresh?: LightRefresh;
  discovery: string;
  cohorts: Cohort[];
  tokens: Record<string, Token>;
  pools: Record<string, Pool>;
  programs: Program[];
}

export interface LightRefresh {
  kind: 'light';
  base: string;
  baseCapturedAt: string;
  minUsd: number;
  refreshedPools: number;
  carriedPools: number;
}

export interface Cohort {
  id: string;
  title: string;
  dek: string;
  selection: string;
  mints: string[];
  source?: CohortSource[];
  frozenFrom?: string;
}

// Fresh: band, page, seedPool, poolCreatedAt, volume24h. Trending: page, rank, seedPool. Listed: rank, coinId, marketCap.
export interface CohortSource {
  mint: string;
  band?: number;
  page?: number;
  rank?: number;
  seedPool?: string;
  poolCreatedAt?: string;
  volume24h?: number;
  coinId?: string;
  marketCap?: number | null;
}

export interface Token {
  mint: string;
  name: string;
  symbol: string;
  pools?: string[];
  excluded?: Excluded[];
  pagesRead?: number;
  truncated?: boolean;
  error?: string;
  tokenProgram?: string;
}

export interface Excluded {
  address?: string;
  reason: string;
}

/** [unix hour start, USD volume] */
export type Candle = [number, number];

export interface Pool {
  address: string;
  name: string;
  dex: string;
  sides: (string | null)[];
  page: number;
  reserveUsd: number;
  createdAt: string | null;
  rolling24h: number;
  slot: number | null;
  owner: string | null;
  dataLength: number;
  links?: Record<string, 'data' | 'pda'>;
  curveComplete?: boolean;
  dexName?: string;
  candles?: Candle[];
  /** Light refresh: candles carried from the base snapshot (below the re-read floor there). */
  carried?: boolean;
  skipped?: string;
  error?: string;
}

export interface Program {
  id: string;
  slot: number;
  labels: Record<string, number>;
  name: string;
}

export interface Latest {
  id: string;
}

// Minimal structural check at the JSON boundary (the snapshot is our own frozen file; this guards against a wrong URL
// or an incompatible schema rather than validating every field).
export function isSnapshot(value: unknown): value is Snapshot {
  if (typeof value !== 'object' || value === null) return false;
  const v = value as Record<string, unknown>;
  return v.schema === 2 && Array.isArray(v.cohorts) && Array.isArray(v.programs) &&
    typeof v.tokens === 'object' && v.tokens !== null && typeof v.pools === 'object' && v.pools !== null &&
    typeof v.start === 'number' && typeof v.end === 'number' && typeof v.genesis === 'string';
}

export function isLatest(value: unknown): value is Latest {
  return typeof value === 'object' && value !== null && typeof (value as Record<string, unknown>).id === 'string';
}
