// Where the page's snapshot comes from: the live API (blackoutd) or the snapshots bundled with the site.
// Pure logic with injected fetching, so it is tested in Node (test/live.test.ts).
import { isLatest, isSnapshot } from './types';
import type { Snapshot } from './types';

/** The frozen snapshot used by the video and the README findings; always bundled with the site. */
export const FROZEN_ID = '2026-12-12-19h-071cc0aa';
export const ID_PATTERN = /^\d{4}-\d{2}-\d{2}-\d{2}h-[a-f0-9]{8}$/;

/** blackoutd's /latest.json (extra members over the bundled {id}). */
export interface LiveLatest {
  id: string;
  kind?: 'full' | 'light' | 'frozen';
  capturedAt?: string;
  frozen?: string;
}

export type Mode = 'live' | 'snapshot';

export interface Loaded {
  data: Snapshot;
  id: string;
  /** live: the API's latest; snapshot: a pinned id (bundled or from the API archive). */
  mode: Mode;
  /** Where the JSON came from, for the download link. */
  url: string;
  live?: LiveLatest;
  /** Why the page shows something other than what was asked for. */
  notice?: string;
}

export interface Deps {
  fetchJSON: (url: string) => Promise<unknown>;
  /** Base URL of the bundled data directory (ends with /). */
  bundled: string;
  /** Base URL of the live API (ends with /), e.g. https://api.channguyen.io.vn/blackout/ */
  api: string;
}

async function snapshotAt(deps: Deps, url: string): Promise<Snapshot> {
  const value = await deps.fetchJSON(url);
  if (!isSnapshot(value)) throw new Error('Unsupported snapshot');
  return value;
}

async function bundledLatest(deps: Deps, notice?: string): Promise<Loaded> {
  const latest = await deps.fetchJSON(deps.bundled + 'latest.json');
  if (!isLatest(latest)) throw new Error('Snapshot unavailable');
  const url = deps.bundled + latest.id + '.json';
  return { data: await snapshotAt(deps, url), id: latest.id, mode: 'snapshot', url, notice };
}

async function liveLatest(deps: Deps): Promise<Loaded> {
  const latest = await deps.fetchJSON(deps.api + 'latest.json');
  if (!isLatest(latest) || !ID_PATTERN.test(latest.id)) throw new Error('Live index unavailable');
  const url = deps.api + 'snapshots/' + latest.id + '.json';
  return { data: await snapshotAt(deps, url), id: latest.id, mode: 'live', url, live: latest as LiveLatest };
}

/**
 * request: the ?snapshot= value. null or "live" → the live API, falling back to the bundled frozen snapshot.
 * A snapshot id → the bundled file, else the API archive; if neither has it, live (then bundled) with a notice.
 */
export async function load(request: string | null, deps: Deps): Promise<Loaded> {
  if (request && ID_PATTERN.test(request)) {
    try {
      const url = deps.bundled + request + '.json';
      return { data: await snapshotAt(deps, url), id: request, mode: 'snapshot', url };
    } catch { /* not bundled */ }
    try {
      const url = deps.api + 'snapshots/' + request + '.json';
      return { data: await snapshotAt(deps, url), id: request, mode: 'snapshot', url };
    } catch { /* pruned or API down */ }
    const notice = 'Snapshot ' + request + ' is no longer available';
    try {
      const live = await liveLatest(deps);
      return { ...live, notice: notice + '; showing the live data.' };
    } catch {
      return bundledLatest(deps, notice + ' and the live data is unreachable; showing the frozen snapshot.');
    }
  }
  try {
    return await liveLatest(deps);
  } catch {
    return bundledLatest(deps, 'Live data is unreachable right now; showing the frozen snapshot.');
  }
}

/** "just now", "23 min ago", "5 h ago", "3 days ago". */
export function ageText(capturedAt: string, now: number): string {
  const ms = now - Date.parse(capturedAt);
  if (!Number.isFinite(ms)) return '';
  const min = Math.floor(ms / 60000);
  if (min < 1) return 'just now';
  if (min < 60) return min + ' min ago';
  const h = Math.floor(min / 60);
  if (h < 48) return h + ' h ago';
  return Math.floor(h / 24) + ' days ago';
}
