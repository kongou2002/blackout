// Rebuilds the frozen Blackout dataset.
//   npm run refresh                      -> select fresh cohorts and collect everything
//   npm run refresh -- public/data/X.json -> keep the cohorts (same mints) of an earlier snapshot, re-collect the rest
//   npm run refresh -- --deepen public/data/X.json -> keep everything, read deeper top-pool pages for mints whose
//                                                    first page was full, verify and collect only the new pools
// Server-side only: the CoinGecko Pro key is read from .env and never written to the dataset or shipped to the site.
import { mkdir, writeFile, readFile, rename } from 'node:fs/promises';
import { createHash } from 'node:crypto';
import { PublicKey } from '@solana/web3.js';
import { KNOWN_PROGRAMS } from '../model.js';

const key = process.env.COINGECKO_PRO_API_KEY;
if (!key) throw new Error('Set COINGECKO_PRO_API_KEY in .env');
const rpcUrl = process.env.SOLANA_RPC_URL || 'https://api.mainnet-beta.solana.com';
const api = 'https://pro-api.coingecko.com/api/v3';
const root = new URL('../public/data/', import.meta.url);
const hour = 3600;
// 24 completed UTC hours; the newest hour must have closed at least 10 minutes before capture.
let end = Math.floor((Date.now() / 1000 - 600) / hour) * hour;
let start = end - 24 * hour;
const MAINNET = '5eykt4UsFv8P8NJdTREpY1vzqKqZKvdpKuc147dw2N9d';
const PUMP_FUN = '6EF8rrecthR5Dkzon8Nwu78hRvfCKubJ14M5uBEwF6P';
const TOKEN_PROGRAMS = {
  TokenkegQfeZyiNwAJbNbGKPFXCWuBvf9Ss623VQ5DA: 'SPL Token',
  TokenzQdBNbLqP5VEhdkAS6EPFLC1PHnBqCXEpPxuEb: 'Token-2022',
};
const excludedMints = new Set([
  'So11111111111111111111111111111111111111112', // wrapped SOL
  'EPjFWdd5AufqSSqeM2qN1xzybapC8G4wEGGkZwyTDt1v', // USDC
  'Es9vMFrzaCERmJfrF4H2FYD4KCoNkY11McCe8BenwNYB', // USDT
]);
const ref = (pool, side) => pool.relationships?.[side]?.data?.id;
const address = id => id?.replace(/^solana_/, '');
const mintPattern = /^[1-9A-HJ-NP-Za-km-z]{32,44}$/;
const sleep = ms => new Promise(resolve => setTimeout(resolve, ms));
const calls = { coingecko: 0, rpc: 0 };

async function request(url, options, label) {
  for (let attempt = 0; ; attempt++) {
    let delay = 1000 * 2 ** attempt;
    try {
      const response = await fetch(url, { ...options, signal: AbortSignal.timeout(30000) });
      if (response.ok) return await response.json();
      if (response.status === 429 || response.status >= 500) {
        const retryAfter = Number(response.headers.get('retry-after'));
        if (Number.isFinite(retryAfter) && retryAfter > 0) delay = Math.max(delay, retryAfter * 1000);
        throw new Error(label + ' HTTP ' + response.status);
      }
      throw Object.assign(new Error(label + ' HTTP ' + response.status), { permanent: true });
    } catch (error) {
      if (error.permanent || attempt >= 4) throw new Error(label + ': ' + error.message);
      await sleep(delay);
    }
  }
}
const cg = path => (calls.coingecko++, request(api + path, { headers: { 'x-cg-pro-api-key': key, accept: 'application/json' } }, path.split('?')[0]));
async function rpc(method, params = []) {
  calls.rpc++;
  const json = await request(rpcUrl, {
    method: 'POST',
    headers: { 'content-type': 'application/json' },
    body: JSON.stringify({ jsonrpc: '2.0', id: 1, method, params }),
  }, 'rpc ' + method);
  if (json.error || !json.result) throw new Error(method + ' failed (' + (json.error?.code ?? 'empty result') + ')');
  return json.result;
}
// Finalized, read-only mainnet account reads, 100 keys per getMultipleAccounts call.
async function accounts(keys, withData) {
  const result = new Map();
  for (let i = 0; i < keys.length; i += 100) {
    const batch = keys.slice(i, i + 100);
    const config = { commitment: 'finalized', encoding: 'base64' };
    if (!withData) config.dataSlice = { offset: 0, length: 0 };
    const read = await rpc('getMultipleAccounts', [batch, config]);
    if (read.value.length !== batch.length) throw new Error('Unexpected RPC account count');
    batch.forEach((k, j) => {
      const value = read.value[j];
      result.set(k, value && { owner: value.owner, executable: value.executable, lamports: value.lamports,
        data: withData ? Buffer.from(value.data[0], 'base64') : null, slot: read.context.slot });
    });
    await sleep(250);
  }
  return result;
}
async function mapLimited(items, fn, label) {
  const output = new Array(items.length);
  let index = 0, done = 0;
  await Promise.all(Array.from({ length: 5 }, async () => {
    while (index < items.length) {
      const i = index++;
      output[i] = await fn(items[i], i);
      if (++done % 50 === 0) console.log('  ' + label + ' ' + done + '/' + items.length);
      await sleep(650);
    }
  }));
  return output;
}

// ---------- 1. Cohorts ----------
const tokens = new Map();
const addToken = (mint, name, symbol) => {
  if (!tokens.has(mint)) tokens.set(mint, { mint, name: name || mint, symbol: symbol || mint.slice(0, 6) });
};
let cohorts = [];
const deepen = process.argv[2] === '--deepen';
let prior = null;
if (deepen) {
  // Keep cohorts, window, pools and candles of an earlier snapshot; only read deeper top-pool pages for
  // mints whose first page was full, then verify and collect the new pools in the same window.
  prior = JSON.parse(await readFile(process.argv[3], 'utf8'));
  if (prior.schema !== 2) throw new Error('Expected a schema 2 snapshot');
  ({ start, end, cohorts } = prior);
  for (const token of Object.values(prior.tokens)) tokens.set(token.mint, token);
  console.log('Deepening', process.argv[3]);
} else if (process.argv[2]) {
  prior = JSON.parse(await readFile(process.argv[2], 'utf8'));
  if (prior.schema !== 2) throw new Error('Expected a schema 2 snapshot');
  for (const cohort of prior.cohorts) {
    for (const mint of cohort.mints) {
      if (!mintPattern.test(mint)) throw new Error('Invalid mint in frozen cohort');
      addToken(mint, prior.tokens[mint].name, prior.tokens[mint].symbol);
    }
  }
  cohorts = prior.cohorts.map(cohort => ({ ...cohort, frozenFrom: cohort.frozenFrom ?? prior.id }));
  console.log('Reusing', cohorts.length, 'frozen cohorts from', process.argv[2]);
} else {
  // A. Fresh launches: Megafilter pools created 24-72h ago, three rolling-24h volume bands, up to 20 mints per band.
  {
    const mints = [], source = [];
    for (const [band, max] of [[100, 1000], [1000, 10000], [10000, null]]) {
      let selected = 0;
      for (let page = 1; page <= 4 && selected < 20; page++) {
        const query = new URLSearchParams({
          networks: 'solana', pool_created_hour_min: '24', pool_created_hour_max: '72',
          sort: 'pool_created_at_desc', include: 'base_token', page, h24_volume_usd_min: band,
        });
        if (max) query.set('h24_volume_usd_max', max);
        const { data, included } = await cg('/onchain/pools/megafilter?' + query);
        const meta = new Map((included ?? []).map(entry => [entry.id, entry.attributes]));
        for (const pool of data) {
          const id = ref(pool, 'base_token');
          const mint = address(id);
          const volume24h = Number(pool.attributes.volume_usd?.h24);
          if (!mint || !mintPattern.test(mint) || excludedMints.has(mint) || mints.includes(mint) || selected >= 20) continue;
          if (!Number.isFinite(volume24h) || volume24h < band || (max && volume24h >= max)) continue;
          mints.push(mint);
          addToken(mint, meta.get(id)?.name, meta.get(id)?.symbol);
          source.push({ mint, band, page, seedPool: pool.attributes.address, poolCreatedAt: pool.attributes.pool_created_at, volume24h });
          selected++;
        }
        if (data.length < 20) break;
      }
    }
    cohorts.push({
      id: 'fresh', title: 'Fresh launches', dek: 'Solana tokens whose seed pool opened 24–72 hours before capture',
      selection: 'CoinGecko onchain Megafilter, network solana, pools created 24–72 hours before capture, newest first. Up to 20 distinct base mints in each rolling-24h pool volume band ($100–$999, $1,000–$9,999, $10,000+), scanning up to four pages per band. Wrapped SOL, USDC and USDT excluded.',
      mints, source,
    });
  }
  // B. Trending: base tokens of CoinGecko's trending Solana pools (24h), first 50 distinct mints.
  {
    const mints = [], source = [];
    for (let page = 1; page <= 5 && mints.length < 50; page++) {
      const { data, included } = await cg('/onchain/networks/solana/trending_pools?include=base_token&duration=24h&page=' + page);
      const meta = new Map((included ?? []).map(entry => [entry.id, entry.attributes]));
      for (const [rank, pool] of data.entries()) {
        const id = ref(pool, 'base_token');
        const mint = address(id);
        if (!mint || !mintPattern.test(mint) || excludedMints.has(mint) || mints.includes(mint) || mints.length >= 50) continue;
        mints.push(mint);
        addToken(mint, meta.get(id)?.name, meta.get(id)?.symbol);
        source.push({ mint, page, rank: (page - 1) * 20 + rank + 1, seedPool: pool.attributes.address });
      }
    }
    cohorts.push({
      id: 'trending', title: 'Trending now', dek: 'Base tokens of CoinGecko’s trending Solana pools (24h)',
      selection: 'CoinGecko onchain trending pools for network solana, duration 24h, pages 1–5. The first 50 distinct base-token mints in rank order. Wrapped SOL, USDC and USDT excluded.',
      mints, source,
    });
  }
  // C. Listed long tail: CoinGecko "Solana Meme" category, market-cap ranks 101-200 within the category, mapped to Solana mints.
  {
    const list = await cg('/coins/list?include_platform=true');
    const platform = new Map(list.map(coin => [coin.id, coin.platforms?.solana]));
    const markets = await cg('/coins/markets?vs_currency=usd&category=solana-meme-coins&order=market_cap_desc&per_page=250&page=1');
    const mints = [], source = [];
    for (const [index, coin] of markets.entries()) {
      const rank = index + 1;
      if (rank < 101 || rank > 200) continue;
      const mint = platform.get(coin.id);
      if (!mint || !mintPattern.test(mint) || excludedMints.has(mint) || mints.includes(mint)) continue;
      mints.push(mint);
      addToken(mint, coin.name, coin.symbol?.toUpperCase());
      source.push({ mint, rank, coinId: coin.id, marketCap: coin.market_cap });
    }
    cohorts.push({
      id: 'listed', title: 'Listed memes #101–200', dek: 'CoinGecko’s Solana Meme category, market-cap ranks 101–200',
      selection: 'CoinGecko /coins/markets for category solana-meme-coins ordered by market cap; positions 101–200 in that list, mapped to their Solana mint with /coins/list?include_platform=true. Coins without a Solana contract address are skipped.',
      mints, source,
    });
  }
}
for (const cohort of cohorts) console.log('Cohort', cohort.id, cohort.mints.length, 'mints');
if (!tokens.size) throw new Error('Cohorts are empty');

// ---------- 2. Top-pool discovery ----------
const pools = new Map(deepen ? Object.entries(prior.pools) : []);
const labels = new Map(deepen ? Object.values(prior.pools).map(p => [p.dex, p.dexName]) : []);
const programs = new Map(deepen ? prior.programs.map(p => [p.id, { id: p.id, slot: p.slot, labels: { ...p.labels } }]) : []);
const DEEP_PAGES = 3;
async function listPools(token, page) {
  const { data, included } = await cg('/onchain/networks/solana/tokens/' + token.mint + '/pools?include=dex&page=' + page);
  for (const dex of included ?? []) if (dex.type === 'dex') labels.set(dex.id, dex.attributes.name);
  const added = [];
  for (const pool of data) {
    const addr = pool.attributes.address;
    const sides = ['base_token', 'quote_token'].map(side => address(ref(pool, side)));
    if (!mintPattern.test(addr) || !sides.includes(token.mint)) {
      token.excluded.push({ address: addr, reason: 'Pool does not list this mint as base or quote' });
      continue;
    }
    if (!token.pools.includes(addr)) token.pools.push(addr);
    if (!pools.has(addr)) {
      const pool_ = {
        address: addr, name: pool.attributes.name, dex: ref(pool, 'dex'), sides, page,
        reserveUsd: Number(pool.attributes.reserve_in_usd) || 0, createdAt: pool.attributes.pool_created_at,
        rolling24h: Number(pool.attributes.volume_usd?.h24) || 0,
      };
      pools.set(addr, pool_);
      added.push(pool_);
    }
  }
  token.pagesRead = page;
  token.truncated = data.length >= 20;
  return added;
}
const fresh = [];
if (!deepen) {
  await mapLimited([...tokens.values()], async token => {
    token.pools = [];
    token.excluded = [];
    try { fresh.push(...await listPools(token, 1)); }
    catch (error) { token.error = 'Top-pool discovery failed'; console.warn(token.mint, error.message); }
  }, 'top pools');
}
// Deeper pages (2..3) only for mints whose previous page was full.
const deep = [...tokens.values()].filter(token => token.truncated && (token.pagesRead ?? 1) < DEEP_PAGES);
console.log('Reading deeper top-pool pages for', deep.length, 'mints with a full first page');
await mapLimited(deep, async token => {
  try {
    for (let page = (token.pagesRead ?? 1) + 1; page <= DEEP_PAGES && token.truncated; page++) fresh.push(...await listPools(token, page));
  } catch (error) { token.error = 'Deeper top-pool discovery failed'; console.warn(token.mint, error.message); }
}, 'deep pages');
console.log('Discovered', fresh.length, 'new pools (' + pools.size + ' total); verifying on Solana mainnet');
if (!pools.size) throw new Error('No pools discovered');

// ---------- 3. On-chain verification ----------
const genesis = await rpc('getGenesisHash');
if (genesis !== MAINNET) throw new Error('SOLANA_RPC_URL must point to Solana mainnet-beta');
const poolAccounts = await accounts(fresh.map(pool => pool.address), true);
const owners = [...new Set([...poolAccounts.values()].map(a => a?.owner).filter(Boolean))];
const programAccounts = await accounts(owners, false);
if (!deepen) {
  const mintAccounts = await accounts([...tokens.keys()], false);
  for (const token of tokens.values()) {
    const owner = mintAccounts.get(token.mint)?.owner;
    token.tokenProgram = TOKEN_PROGRAMS[owner] ?? (owner ? 'Other owner' : 'Missing');
  }
}
for (const pool of fresh) {
  const account = poolAccounts.get(pool.address);
  pool.slot = account?.slot ?? null;
  pool.owner = account?.owner ?? null;
  pool.dataLength = account?.data?.length ?? 0;
  if (!account) { pool.error = 'Pool account not found at finalized commitment'; continue; }
  if (account.executable || !programAccounts.get(account.owner)?.executable) {
    pool.error = 'Owner is not an executable program'; continue;
  }
  // Link each listed mint to the pool on chain: the mint's 32 bytes appear in the pool account data, or
  // (Pump.fun bonding curves, which do not store the mint) the pool address is the ["bonding-curve", mint] PDA.
  pool.links = {};
  for (const mint of pool.sides.filter(Boolean)) {
    const bytes = new PublicKey(mint).toBuffer();
    if (account.data.indexOf(bytes) >= 0) pool.links[mint] = 'data';
    else if (pool.owner === PUMP_FUN) {
      const [pda] = PublicKey.findProgramAddressSync([Buffer.from('bonding-curve'), bytes], new PublicKey(PUMP_FUN));
      if (pda.toBase58() === pool.address) pool.links[mint] = 'pda';
    }
  }
  if (pool.owner === PUMP_FUN && account.data.length > 48) pool.curveComplete = account.data[48] === 1;
  const program = programs.get(pool.owner) ?? { id: pool.owner, slot: programAccounts.get(pool.owner).slot, labels: {} };
  const label = labels.get(pool.dex) ?? pool.dex ?? 'Unlabeled';
  program.labels[label] = (program.labels[label] ?? 0) + 1;
  programs.set(pool.owner, program);
  pool.dexName = label;
}
console.log('Verified owners;', programs.size, 'executable owner programs in total; collecting completed hourly candles');

// ---------- 4. Completed hourly OHLCV ----------
// Page-1 pools are always fetched. Deeper-page pools are fetched only if CoinGecko reports any rolling 24h volume;
// the rest are recorded as inactive without a candle request.
for (const pool of fresh) {
  if (!pool.error && pool.page > 1 && !(pool.rolling24h > 0)) { pool.candles = []; pool.skipped = 'No rolling 24h volume reported on a deeper page'; }
}
await mapLimited(fresh.filter(pool => !pool.error && !pool.skipped), async pool => {
  try {
    const path = '/onchain/networks/solana/pools/' + pool.address + '/ohlcv/hour?aggregate=1&limit=25&currency=usd&include_empty_intervals=true&before_timestamp=' + end;
    const json = await cg(path);
    const candles = json.data?.attributes?.ohlcv_list;
    if (!Array.isArray(candles)) throw new Error('Missing OHLCV list');
    pool.candles = candles.filter(row => Number.isInteger(row[0]) && row[0] % hour === 0 && row[0] >= start && row[0] < end)
      .map(row => [row[0], Number(row[5])]).sort((a, b) => a[0] - b[0]);
    if (pool.candles.some(row => !Number.isFinite(row[1]) || row[1] < 0) ||
        new Set(pool.candles.map(row => row[0])).size !== pool.candles.length) throw new Error('Invalid or duplicate candle');
  } catch (error) {
    delete pool.candles;
    pool.error = 'Hourly OHLCV unavailable';
    console.warn(pool.address, error.message);
  }
}, 'ohlcv');

// ---------- 5. Write snapshot ----------
if (deepen) { calls.coingecko += prior.calls.coingecko; calls.rpc += prior.calls.rpc; }
const snapshot = {
  schema: 2, capturedAt: deepen ? prior.capturedAt : new Date().toISOString(), start, end, genesis, calls,
  ...(deepen ? { deepenedAt: new Date().toISOString(), deepenedFrom: prior.id } : {}),
  discovery: 'CoinGecko top pools page 1 for every mint; pages 2–' + DEEP_PAGES + ' when the previous page was full (20 pools).',
  cohorts,
  tokens: Object.fromEntries(tokens),
  pools: Object.fromEntries(pools),
  programs: [...programs.values()].map(program => ({
    ...program,
    name: KNOWN_PROGRAMS[program.id] ?? Object.keys(program.labels).sort((a, b) => program.labels[b] - program.labels[a] || a.localeCompare(b))[0],
  })),
};
const json = JSON.stringify(snapshot);
const id = new Date(end * 1000).toISOString().slice(0, 13).replace('T', '-') + 'h-' + createHash('sha256').update(json).digest('hex').slice(0, 8);
await mkdir(root, { recursive: true });
await writeFile(new URL(id + '.json', root), JSON.stringify({ id, ...snapshot }) + '\n');
await writeFile(new URL('.latest.tmp', root), JSON.stringify({ id }) + '\n');
await rename(new URL('.latest.tmp', root), new URL('latest.json', root));
const bad = [...pools.values()].filter(pool => pool.error).length;
const stillTruncated = [...tokens.values()].filter(token => token.truncated).length;
console.log(id, '·', tokens.size, 'mints ·', pools.size, 'pools ·', programs.size, 'programs ·', bad, 'excluded pools ·',
  stillTruncated, 'mints still truncated ·', calls.coingecko, 'CoinGecko calls ·', calls.rpc, 'RPC calls');
