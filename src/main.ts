import '../style.css';
import { analyze, bestPair, cohortOf, defaultFloor, exclusion, floors, leadProgram, programName, tradedHours, volume } from './model';
import type { Result, Status } from './model';
import { ageText, FROZEN_ID, ID_PATTERN, load } from './live';
import type { Loaded } from './live';
import type { Snapshot } from './types';

function $<T extends HTMLElement = HTMLElement>(id: string): T {
  const element = document.getElementById(id);
  if (!element) throw new Error('Missing #' + id);
  return element as T;
}
const escape = (value: unknown): string => String(value ?? '').replace(/[&<>"']/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[c] as string);
const dollars = new Intl.NumberFormat('en-US', { style: 'currency', currency: 'USD', maximumFractionDigits: 0 }).format;
const num = (n: number | null): string => (n as number).toLocaleString('en-US');
const pct = (a: number, b: number): string => b ? Math.round(100 * a / b) + '%' : '–';
const utc = (seconds: number): string => new Date(seconds * 1000).toISOString().slice(0, 16).replace('T', ' ');
const day = (seconds: number): string => new Date(seconds * 1000).toLocaleDateString('en-US', { month: 'short', day: 'numeric', year: 'numeric', timeZone: 'UTC' });
const short = (text: string): string => text.slice(0, 4) + '…' + text.slice(-4);
const explorer = (address: string): string => 'https://explorer.solana.com/address/' + encodeURIComponent(address);
const base = import.meta.env.BASE_URL + 'data/';
// The live service (backend/cmd/blackoutd). Override at build time with VITE_BLACKOUT_API.
const api = ((import.meta.env.VITE_BLACKOUT_API as string | undefined) ?? 'https://api.channguyen.io.vn/blackout').replace(/\/?$/, '/');
const statusText: Record<Status, string> = { lost: 'Goes dark', live: 'Stays lit', none: 'No baseline' };
const filters = { all: 'All mints', lost: 'Goes dark', live: 'Stays lit', none: 'No baseline', incomplete: 'Incomplete discovery (†)' };
type Filter = keyof typeof filters;
const DEPTH = ['#b8321f', '#c77d0a', '#2078a8'];
const statusOrder: Record<Status, number> = { lost: 0, live: 1, none: 2 };
let data: Snapshot, id: string, source: Loaded, cohortId: string, floor: number, off: string[] = [], result: Result, show: Filter = 'all';

async function json(url: string): Promise<unknown> {
  const response = await fetch(url);
  if (!response.ok) throw new Error('Snapshot unavailable');
  return response.json();
}

async function start(): Promise<void> {
  const query = new URLSearchParams(location.search);
  source = await load(query.get('snapshot'), { fetchJSON: json, bundled: base, api });
  data = source.data;
  id = source.id;
  cohortId = cohortOf(data, query.get('cohort')).id;
  floor = floors.includes(Number(query.get('floor'))) ? Number(query.get('floor')) : defaultFloor;
  const requested = query.get('off');
  off = requested === 'none' ? [] : requested
    ? requested.split(',').filter(p => data.programs.some(program => program.id === p))
    : [leadProgram(data, cohortId, floor)].filter((p): p is string => Boolean(p));
  const total = Object.keys(data.tokens).length;
  $('stamp').textContent = (id === FROZEN_ID ? 'FROZEN ' : source.mode === 'live' ? 'LIVE · ' : 'SNAPSHOT ') + day(data.end).toUpperCase();
  renderSource();
  setInterval(renderAge, 60000);
  $('lede').textContent = (id === FROZEN_ID ? 'We froze ' : 'We sampled ') + num(total) + ' Solana tokens in ' + data.cohorts.length + ' named cohorts, found where each one actually traded during 24 completed hours, and read every pool account on Solana mainnet to learn which program really runs it. Then we pulled the plug, one program at a time.';
  $('window').textContent = utc(data.start) + ' → ' + utc(data.end).slice(11) + ' UTC';
  $('selection').innerHTML = data.cohorts.map(c => '<p><strong>' + escape(c.title) + ' (' + c.mints.length + ' mints).</strong> ' + escape(c.selection) + '</p>').join('') +
    '<p>Rows are mint addresses; identical symbols can be different tokens.</p>';
  $('provenance').textContent = 'Snapshot ' + id + ' · captured ' + data.capturedAt.replace('T', ' ').slice(0, 16) + ' UTC · ' +
    num(data.calls.coingecko) + ' CoinGecko API calls · ' + num(data.calls.rpc) + ' Solana RPC calls · ' + num(Object.keys(data.pools).length) +
    ' pools · ' + data.programs.length + ' verified owner programs · Solana genesis ' + short(data.genesis) + '.' +
    (data.refresh ? ' Light refresh of ' + data.refresh.base + ' (captured ' + data.refresh.baseCapturedAt.replace('T', ' ').slice(0, 16) +
      ' UTC): hourly candles re-read for the ' + num(data.refresh.refreshedPools) + ' pools with at least ' + dollars(data.refresh.minUsd) +
      ' in the base window; cohorts, pools and owners as in the base; ' + num(data.refresh.carriedPools) + ' quieter pools carry their base candles.' : '') +
    (id === FROZEN_ID ? ' Rebuild with npm run refresh.' : '');
  $<HTMLAnchorElement>('raw').href = source.url;
  $('raw').textContent = 'Download ' + (id === FROZEN_ID ? 'the frozen' : 'this') + ' dataset (JSON)';
  $('raw').hidden = false;
  $<HTMLButtonElement>('share').disabled = false;
  $('filter').innerHTML = Object.entries(filters).map(([k, v]) => '<option value="' + k + '">' + v + '</option>').join('');
  render();
}

// The data source bar: Live or a pinned snapshot, the age of the data, and any fallback notice.
function renderSource(): void {
  const options: [string, string][] = [['live', 'Live (refreshed by the API)'], [FROZEN_ID, 'Frozen · Dec 12, 2026 (video and README)']];
  const selected = source.mode === 'live' ? 'live' : id;
  if (!options.some(([value]) => value === selected)) options.push([id, 'Snapshot ' + id]);
  $('snapshot-pick').innerHTML = options.map(([value, label]) => '<option value="' + escape(value) + '"' + (value === selected ? ' selected' : '') + '>' + escape(label) + '</option>').join('');
  $('notice').textContent = source.notice ?? '';
  $('notice').hidden = !source.notice;
  renderAge();
}
function renderAge(): void {
  const captured = data.capturedAt.replace('T', ' ').slice(0, 16) + ' UTC';
  $('age').textContent = source.mode === 'live' ? 'updated ' + ageText(data.capturedAt, Date.now()) + (data.refresh ? ' · light refresh' : '') : 'captured ' + captured;
  $('age').title = 'Captured ' + captured + ' · window ' + utc(data.start) + ' → ' + utc(data.end).slice(11) + ' UTC';
}

// Shared links pin the snapshot id (reproducible); the address bar keeps ?snapshot=live so a reload follows the API.
function shareURL(pin = true): string {
  const url = new URL(location.href);
  url.search = new URLSearchParams({ snapshot: pin || source.mode !== 'live' ? id : 'live', cohort: cohortId, floor: String(floor), off: off.length ? off.join(',') : 'none' }).toString();
  url.hash = '';
  return url.href;
}
function names(ids: string[]): string {
  const list = ids.map(p => programName(data, p));
  return list.length <= 2 ? list.join(' and ') : list.slice(0, -1).join(', ') + ' and ' + list[list.length - 1];
}
function scenario(): string {
  return off.length ? 'If ' + names(off) + (off.length > 1 ? ' go dark' : ' goes dark') : 'All programs switched on';
}
function headline(): string {
  const c = result.cohort.title.toLowerCase();
  return result.lost + ' of ' + result.baseline + ' ' + c + ' with an active market lose every observed active venue';
}

function render(): void {
  history.replaceState(null, '', shareURL(false) + location.hash);
  result = analyze(data, cohortId, floor, off);
  const cohort = result.cohort;
  $('cohorts').innerHTML = data.cohorts.map(c => '<button type="button" data-cohort="' + c.id + '" aria-pressed="' + (c.id === cohortId) + '">' +
    escape(c.title) + '<small>' + c.mints.length + ' mints</small></button>').join('');
  $('cohort-dek').textContent = cohort.dek + '.';
  $('programs').innerHTML = '<button type="button" class="reset" data-program="none"' + (off.length ? '' : ' disabled') + '>Switch everything back on</button>' +
    result.programs.map(p => {
      const isOff = off.includes(p.id);
      return '<button type="button" class="switch" data-program="' + p.id + '" aria-pressed="' + isOff + '" title="' + escape(p.id) + '">' +
        '<span class="toggle" aria-hidden="true"></span><span class="pname">' + escape(p.name) + '<small>' + short(p.id) + ' · ' +
        p.mints + ' mints · ' + p.sole + ' only here</small></span><b>' + (isOff ? 'OFF' : 'ON') + '</b></button>';
    }).join('');
  $('floors').innerHTML = floors.map(v => '<button type="button" data-floor="' + v + '" aria-pressed="' + (v === floor) + '">' + dollars(v) + '</button>').join('');

  $('scenario').textContent = scenario();
  $('lost-count').innerHTML = result.lost + '<small>/' + result.baseline + '</small>';
  $('tally-text').innerHTML = escape(cohort.title.toLowerCase()) + ' with an active market lose <em>every</em> observed active venue <span class="pct">' +
    pct(result.lost, result.baseline) + '</span>';
  const tiles = [...result.rows].sort((a, b) => statusOrder[a.status] - statusOrder[b.status]);
  $('tiles').setAttribute('aria-label', headline() + '; ' + result.none + ' without a baseline.');
  $('tiles').innerHTML = tiles.map(row => '<i class="' + row.status + '" title="' + escape(row.token.symbol) + ' · ' + statusText[row.status] + '"></i>').join('');
  $('legend').innerHTML = ([['lost', result.lost, 'go dark'], ['live', result.live, 'stay lit'], ['none', result.none, 'no baseline']] as const)
    .map(([k, n, label]) => '<span><i class="' + k + '"></i>' + n + ' ' + label + '</span>').join('');
  renderFindings();
  renderTable();
}

function renderFindings(): void {
  const per = data.cohorts.map(c => {
    const baseline = analyze(data, c.id, floor, []);
    const lead = leadProgram(data, c.id, floor);
    const single = lead ? analyze(data, c.id, floor, [lead]) : baseline;
    return { c, baseline, lead, single, pair: bestPair(data, c.id, floor, baseline.programs) };
  });
  const totalMints = Object.keys(data.tokens).length;
  const multi = data.programs.filter(p => Object.keys(p.labels).length > 1);
  const sentences: string[] = [];
  const order = [...per].sort((a, b) => b.baseline.depth[0] / (b.baseline.baseline || 1) - a.baseline.depth[0] / (a.baseline.baseline || 1));
  sentences.push('<p class="first">Count only the pools that did at least <strong>' + dollars(floor) + '</strong> of volume in the 24 completed hours ending ' +
    utc(data.end) + ' UTC, then ask how many separate programs each token can still trade on. Among tokens with an active market, ' +
    order.map(x => '<strong>' + pct(x.baseline.depth[0], x.baseline.baseline) + '</strong> of ' + escape(x.c.title.toLowerCase())).join(', ').replace(/, ([^,]*)$/, ' and $1') +
    ' traded on a single program.</p>');
  sentences.push('<p>' + per.map(x => x.lead
    ? 'Switch off <strong>' + escape(programName(data, x.lead)) + '</strong> alone and ' + x.single.lost + ' of ' + x.baseline.baseline + ' ' +
      escape(x.c.title.toLowerCase()) + ' (' + pct(x.single.lost, x.baseline.baseline) + ') lose every observed active venue.'
    : escape(x.c.title) + ': no mint reaches the floor.').join(' ') + '</p>');
  const pairLine = per.filter(x => x.pair && x.pair.lost > x.single.lost)
    .map(x => 'for ' + escape(x.c.title.toLowerCase()) + ', switching off ' + escape(names(x.pair!.ids)) + ' together darkens ' + x.pair!.lost + ' of ' + x.baseline.baseline);
  if (pairLine.length) sentences.push('<p>Two programs are enough to go further: ' + pairLine.join('; ') + '.</p>');
  const byLabel = new Map<string, string[]>();
  for (const p of data.programs) for (const l of Object.keys(p.labels)) byLabel.set(l, [...(byLabel.get(l) ?? []), p.id]);
  const splitLabels = [...byLabel].filter(([, ids]) => ids.length > 1)
    .map(([l, ids]) => 'CoinGecko’s “' + escape(l) + '” label covers ' + ids.length + ' programs (' + escape(names(ids)) + ')');
  const shared = multi.map(p => Object.keys(p.labels).length + ' brands (' + Object.keys(p.labels).map(escape).join(', ') + ') all run on <strong>' + escape(programName(data, p.id)) + '</strong>');
  sentences.push('<p>Brands are not programs. ' + [...shared, ...splitLabels].join('; ') + '. The switch works on owner programs, because a program is what fails, upgrades or gets paused as one unit.</p>');
  sentences.push('<p class="caveat">This is a bounded sample of ' + num(totalMints) + ' mints, not the market. “Lose every observed active venue” means no pool in our sample of CoinGecko top pools cleared the floor outside the switched-off programs. It is not a claim that a token cannot be traded.</p>');
  $('prose').innerHTML = sentences.join('');

  $('depth-sub').textContent = 'Share of mints with an active market, by number of distinct owner programs with a pool ≥ ' + dollars(floor);
  $('depth').innerHTML = per.map(({ c, baseline }) => {
    const total = baseline.baseline;
    const segs = baseline.depth.map((n, i) => n ? '<span class="seg" style="flex-grow:' + n + ';background:' + DEPTH[i] + '" title="' +
      ['1 program', '2 programs', '3+ programs'][i] + ': ' + n + ' of ' + total + '">' + (n / total >= 0.08 ? pct(n, total) : '') + '</span>' : '').join('');
    return '<div class="bar-row"><div class="bar-label">' + escape(c.title) + '<small>' + total + ' of ' + c.mints.length + ' with a baseline</small></div>' +
      '<div class="bar">' + (total ? segs : '<span class="empty-bar">No mint reaches the floor</span>') + '</div></div>';
  }).join('');
  $('depth-legend').innerHTML = ['1 program', '2 programs', '3+ programs'].map((l, i) => '<span><i style="background:' + DEPTH[i] + '"></i>' + l + '</span>').join('');

  $('worst').innerHTML = '<table class="mini"><thead><tr><th>Cohort</th><th>Switch off</th><th>Go dark</th><th>Share</th></tr></thead><tbody>' +
    per.map(x => '<tr><td>' + escape(x.c.title) + '</td><td>' + (x.lead ? '<button type="button" class="linkish" data-try="' + x.c.id + ':' + x.lead + '">' +
      escape(programName(data, x.lead)) + '</button>' : '–') + '</td><td>' + x.single.lost + ' / ' + x.baseline.baseline + '</td><td><span class="share-bar"><i style="width:' +
      (x.baseline.baseline ? 100 * x.single.lost / x.baseline.baseline : 0) + '%"></i></span>' + pct(x.single.lost, x.baseline.baseline) + '</td></tr>').join('') +
    '</tbody></table><h4 class="mini-head">Two programs at once</h4><table class="mini"><thead><tr><th>Cohort</th><th>Switch off</th><th>Go dark</th><th>Share</th></tr></thead><tbody>' +
    per.filter(x => x.pair).map(x => '<tr><td>' + escape(x.c.title) + '</td><td><button type="button" class="linkish" data-try="' + x.c.id + ':' + x.pair!.ids.join(',') + '">' +
      escape(names(x.pair!.ids)) + '</button></td><td>' + x.pair!.lost + ' / ' + x.baseline.baseline + '</td><td><span class="share-bar"><i style="width:' +
      100 * x.pair!.lost / x.baseline.baseline + '%"></i></span>' + pct(x.pair!.lost, x.baseline.baseline) + '</td></tr>').join('') +
    '</tbody></table><p class="source">Pairs searched among the eight programs with the most mints in each cohort. Click a program to load that scenario. Floor ' + dollars(floor) + '.</p>';

  const labelPrograms = new Map<string, number>();
  for (const p of data.programs) for (const l of Object.keys(p.labels)) labelPrograms.set(l, (labelPrograms.get(l) ?? 0) + 1);
  const split = (l: string): boolean => (labelPrograms.get(l) ?? 0) > 1;
  $('brands').innerHTML = '<table class="mini"><thead><tr><th>Owner program (on chain)</th><th>CoinGecko labels · sampled pools</th></tr></thead><tbody>' +
    [...data.programs].sort((a, b) => Object.keys(b.labels).length - Object.keys(a.labels).length ||
      Number(Object.keys(b.labels).some(split)) - Number(Object.keys(a.labels).some(split)) ||
      sum(b.labels) - sum(a.labels)).slice(0, 10).map(p =>
      '<tr><td><a href="' + explorer(p.id) + '" target="_blank" rel="noopener">' + escape(programName(data, p.id)) + '</a><small>' + short(p.id) + '</small></td><td>' +
      Object.entries(p.labels).sort((a, b) => b[1] - a[1]).map(([l, n]) => '<span class="chip' + (split(l) ? ' split' : '') + '">' + escape(l) + ' · ' + n + '</span>').join(' ') +
      '</td></tr>').join('') + '</tbody></table><p class="source">Top 10 of ' + data.programs.length + ' programs; counts are sampled pools. Well-known program ids are named from their public deployments; others take the most common CoinGecko label among their pools. Outlined chips: a label spread across more than one program.</p>';
}
const sum = (labels: Record<string, number>): number => Object.values(labels).reduce((a, b) => a + b, 0);

function renderTable(): void {
  const { rows, programs } = result;
  $('matrix-kicker').textContent = 'THE MATRIX · ' + result.cohort.title.toUpperCase() + ' · ' + rows.length + ' MINTS';
  $('matrix-summary').textContent = scenario() + ': ' + headline() + '. ' + result.none + ' had no pool at ' + dollars(floor) + '. ' +
    result.incomplete + ' marked † for incomplete discovery or excluded pools.';
  const sorted = rows.filter(row => show === 'all' || show === row.status || (show === 'incomplete' && row.incomplete))
    .sort((a, b) => statusOrder[a.status] - statusOrder[b.status] || Number(b.affected) - Number(a.affected) || b.groups.size - a.groups.size);
  const columns = programs.map(p => '<th scope="col" class="' + (off.includes(p.id) ? 'switched' : '') + '" title="' + escape(p.id) + '">' +
    escape(p.name) + '<small>' + short(p.id) + '</small></th>').join('');
  const body = sorted.map(({ token, groups, status, incomplete }) => {
    const cells = programs.map(p => {
      const pools = groups.get(p.id);
      if (!pools) return '<td><span class="empty">·</span></td>';
      const usd = pools.reduce((s, x) => s + x.usd, 0);
      return '<td><span class="cell ' + (off.includes(p.id) ? 'lost' : 'live') + '" title="' + pools.length + ' active pool(s), ' + dollars(usd) + ' in 24h">' + pools.length + '</span></td>';
    }).join('');
    const gap = incomplete ? '<span class="gap" title="Incomplete discovery or excluded pools">†</span>' : '';
    return '<tr><th scope="row"><button class="mint" type="button" data-mint="' + token.mint + '"><span>' + escape(token.symbol) + gap + '</span><small>' +
      short(token.mint) + '</small></button></th>' + cells + '<td><span class="badge ' + status + '">' + statusText[status] + '</span></td></tr>';
  }).join('');
  $('table').innerHTML = '<table><caption>Active pools per verified owner program at ' + dollars(floor) + '. Select a mint for its on-chain evidence.</caption>' +
    '<thead><tr><th scope="col">Mint</th>' + columns + '<th scope="col">Outcome</th></tr></thead><tbody>' +
    (body || '<tr><td class="no-rows" colspan="' + (programs.length + 2) + '">No mints match this filter.</td></tr>') + '</tbody></table>';
}

function dialog(target: string, html: string): void {
  const el = $<HTMLDialogElement>(target);
  el.innerHTML = html + '<form method="dialog"><button type="submit">Close</button></form>';
  el.showModal();
}
function inspect(mint: string): void {
  const row = result.rows.find(entry => entry.token.mint === mint);
  if (!row) return;
  const token = row.token;
  const source = result.cohort.source?.find(s => s.mint === mint);
  const origin = source ? (source.band ? 'Seed pool volume band ' + dollars(source.band) + '+, created ' + utc(Date.parse(source.poolCreatedAt ?? '') / 1000) + ' UTC'
    : source.coinId ? 'Category rank #' + source.rank + ' (' + source.coinId + ')' : 'Trending rank #' + source.rank) : '';
  const pools = (token.pools ?? []).map(a => data.pools[a]);
  const usable = pools.filter(p => !exclusion(p, mint)).sort((a, b) => volume(b) - volume(a));
  const items = usable.map(pool => {
    const usd = volume(pool);
    const owner = pool.owner as string; // usable pools have a verified owner
    const label = usd < floor ? 'Below floor' : off.includes(owner) ? 'Switched off' : 'Active venue';
    const link = pool.links?.[mint] === 'pda' ? 'pool = bonding-curve PDA of mint' : 'mint bytes found in pool account';
    return '<li class="' + (usd < floor ? 'below' : off.includes(owner) ? 'off' : 'on') + '"><strong>' + escape(pool.name) + ' <em>' + label + '</em></strong>' +
      '<span>' + dollars(usd) + ' over 24h · ' + tradedHours(pool) + ' of 24 hours traded · CoinGecko label ' + escape(pool.dexName) + '</span>' +
      '<span>Owner <a target="_blank" rel="noopener" href="' + explorer(owner) + '">' + escape(programName(data, owner)) + ' ' + short(owner) + '</a> · ' +
      link + (pool.curveComplete ? ' · curve marked complete on chain' : '') + ' · <a target="_blank" rel="noopener" href="' + explorer(pool.address) + '">pool ' +
      short(pool.address) + '</a> · finalized slot ' + num(pool.slot) + '</span></li>';
  }).join('');
  const excluded = row.excluded.map(x => '<li><strong>' + escape(x.address ? short(x.address) : 'Pool') + '</strong><span>' + escape(x.reason) + '</span></li>').join('');
  const notes = [token.error, token.truncated ? 'CoinGecko returned a full page of 20 pools; smaller pools may exist beyond it.' : ''].filter(Boolean);
  dialog('inspect', '<p class="kicker dark">MINT EVIDENCE · ' + escape(result.cohort.title.toUpperCase()) + '</p><h2 id="inspect-title">' + escape(token.symbol) + '</h2>' +
    '<p>' + escape(token.name) + ' · <a target="_blank" rel="noopener" href="' + explorer(mint) + '">' + short(mint) + '</a> · ' + escape(token.tokenProgram) + ' mint' +
    (origin ? '<br><small>' + escape(origin) + '</small>' : '') + '</p>' +
    '<p><span class="badge ' + row.status + '">' + statusText[row.status] + '</span> ' + row.groups.size + ' program(s) with an active venue at ' + dollars(floor) + '</p>' +
    '<h3>Sampled pools</h3><ul class="evidence">' + (items || '<li>No verified pools with candles.</li>') + '</ul>' +
    (excluded || notes.length ? '<h3>Discovery gaps</h3>' + notes.map(n => '<p>' + escape(n) + '</p>').join('') + '<ul class="evidence">' + excluded + '</ul>' : '') +
    '<p class="dialog-credit">Data by CoinGecko API · ownership from Solana mainnet</p>');
}

function drawCard(): HTMLCanvasElement {
  const W = 1200, H = 630;
  const canvas = document.createElement('canvas');
  canvas.width = W; canvas.height = H;
  const g = canvas.getContext('2d');
  if (!g) throw new Error('Canvas unavailable');
  g.fillStyle = '#0f1014'; g.fillRect(0, 0, W, H);
  const text = (s: string, x: number, y: number, font: string, color: string, max = 1060): void => { g.font = font; g.fillStyle = color; g.fillText(s, x, y, max); };
  text('BLACKOUT', 64, 78, '800 26px ui-monospace, Menlo, monospace', '#f4b942');
  text('SOLANA DEX COUNTERFACTUAL · ' + result.cohort.title.toUpperCase() + ' · ' + dollars(floor) + ' FLOOR PER POOL', 230, 78, '600 18px ui-monospace, Menlo, monospace', '#9a9aa6', 900);
  let size = 52;
  g.font = '600 ' + size + 'px Georgia, serif';
  while (g.measureText(scenario() + '…').width > W - 128 && size > 30) g.font = '600 ' + (size -= 2) + 'px Georgia, serif';
  text(scenario() + '…', 64, 160, g.font, '#f5f2ea', W - 128);
  text(String(result.lost), 64, 340, '700 150px Georgia, serif', '#ff6b4a');
  g.font = '700 150px Georgia, serif';
  const w = g.measureText(String(result.lost)).width;
  text('/ ' + result.baseline, 64 + w + 16, 340, '400 70px Georgia, serif', '#9a9aa6');
  text(result.cohort.title.toLowerCase() + ' with an active market', 64, 395, '28px Georgia, serif', '#f5f2ea', 580);
  text('lose every observed active venue (' + pct(result.lost, result.baseline) + ')', 64, 433, '28px Georgia, serif', '#f5f2ea', 580);
  const rows = [...result.rows].sort((a, b) => statusOrder[a.status] - statusOrder[b.status]);
  const cols = rows.length > 60 ? 12 : 10, cell = rows.length > 60 ? 28 : 34, gap = 6, x0 = W - 64 - cols * (cell + gap) + gap, y0 = 205;
  rows.slice(0, 120).forEach((row, i) => {
    const x = x0 + (i % cols) * (cell + gap), y = y0 + Math.floor(i / cols) * (cell + gap);
    if (row.status === 'live') { g.fillStyle = '#f4b942'; g.fillRect(x, y, cell, cell); }
    else if (row.status === 'lost') { g.fillStyle = '#23232a'; g.fillRect(x, y, cell, cell); g.strokeStyle = '#ff6b4a'; g.lineWidth = 2; g.strokeRect(x + 1, y + 1, cell - 2, cell - 2); }
    else { g.strokeStyle = '#3a3a44'; g.lineWidth = 1.5; g.strokeRect(x + 1, y + 1, cell - 2, cell - 2); }
  });
  text(result.live + ' stay lit · ' + result.none + ' no baseline · 24 completed hours to ' + utc(data.end) + ' UTC', 64, 500, '20px ui-monospace, Menlo, monospace', '#c9c6bd', 560);
  g.fillStyle = '#2a2a33'; g.fillRect(64, 540, W - 128, 1);
  text('Bounded sample of CoinGecko top pools · owners verified on Solana mainnet · not a claim that tokens cannot trade', 64, 572, '17px ui-monospace, Menlo, monospace', '#9a9aa6');
  text('Data by CoinGecko API', 64, 600, '700 17px ui-monospace, Menlo, monospace', '#f4b942');
  return canvas;
}
function downloadCard(): void {
  drawCard().toBlob(blob => {
    if (!blob) return;
    const url = URL.createObjectURL(blob);
    const link = document.createElement('a');
    link.href = url;
    link.download = 'blackout-' + cohortId + '-' + floor + '.png';
    link.click();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  });
}
const closest = (event: Event, selector: string): HTMLElement | null =>
  event.target instanceof Element ? event.target.closest<HTMLElement>(selector) : null;

$('share').addEventListener('click', () => {
  const card = drawCard().toDataURL('image/png');
  const post = scenario() + ': ' + headline() + ' (bounded sample, ' + dollars(floor) + ' floor). Data by CoinGecko API.';
  dialog('sharing', '<p class="kicker dark">SHARE THIS RESULT</p><h2 id="sharing-title">' + escape(scenario()) + '</h2>' +
    '<img class="card-preview" alt="Share card: ' + escape(headline()) + '" src="' + card + '">' +
    '<label class="share-label">Link that restores this cohort, switch and floor<input id="share-url" readonly value="' + escape(shareURL()) + '"></label>' +
    '<div class="share-actions"><button id="copy" type="button">Copy link</button><button id="png" type="button">Download card (PNG)</button>' +
    '<a class="button" target="_blank" rel="noopener" href="https://x.com/intent/post?text=' + encodeURIComponent(post) + '&url=' + encodeURIComponent(shareURL()) + '">Post on X</a></div>' +
    '<p id="copy-status" role="status"></p>');
  $('copy').addEventListener('click', async () => {
    try { await navigator.clipboard.writeText($<HTMLInputElement>('share-url').value); $('copy-status').textContent = 'Link copied.'; }
    catch { $<HTMLInputElement>('share-url').select(); $('copy-status').textContent = 'Copy the selected link.'; }
  });
  $('png').addEventListener('click', downloadCard);
});
$('cohorts').addEventListener('click', event => {
  const button = closest(event, '[data-cohort]');
  if (!button) return;
  cohortId = button.dataset.cohort as string;
  off = [leadProgram(data, cohortId, floor)].filter((p): p is string => Boolean(p));
  render();
});
$('floors').addEventListener('click', event => {
  const button = closest(event, '[data-floor]');
  if (!button) return;
  floor = Number(button.dataset.floor);
  render();
  $('floors').querySelector<HTMLElement>('[data-floor="' + floor + '"]')?.focus({ preventScroll: true });
});
$('programs').addEventListener('click', event => {
  const button = closest(event, '[data-program]');
  if (!button) return;
  const p = button.dataset.program as string;
  off = p === 'none' ? [] : off.includes(p) ? off.filter(x => x !== p) : [...off, p];
  render();
  $('programs').querySelector<HTMLElement>('[data-program="' + p + '"]')?.focus({ preventScroll: true });
});
$('findings').addEventListener('click', event => {
  const button = closest(event, '[data-try]');
  if (!button) return;
  const [c, p] = (button.dataset.try as string).split(':');
  cohortId = c; off = p.split(',');
  render();
  $('switch').scrollIntoView({ behavior: 'smooth' });
});
$('snapshot-pick').addEventListener('change', event => {
  const value = (event.target as HTMLSelectElement).value;
  if (value !== 'live' && !ID_PATTERN.test(value)) return;
  const url = new URL(location.href);
  url.search = new URLSearchParams({ snapshot: value, cohort: cohortId, floor: String(floor) }).toString();
  location.assign(url.href);
});
$('filter').addEventListener('change', event => { show = (event.target as HTMLSelectElement).value as Filter; renderTable(); });
$('table').addEventListener('click', event => {
  const button = closest(event, '[data-mint]');
  if (button) inspect(button.dataset.mint as string);
});
start().catch((error: unknown) => {
  console.error(error);
  $('scenario').textContent = 'Snapshot unavailable';
  $('lede').textContent = 'The requested dataset could not be loaded. Open Blackout without a snapshot parameter to use the latest dataset.';
});
