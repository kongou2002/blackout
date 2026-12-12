# Blackout

**Switch off one Solana DEX. Watch the long tail go dark.**

**Live:** https://kongou2002.github.io/blackout/ · Data by CoinGecko API

Blackout is an interactive data story for the Long Tail hackathon (Analytics, Data & Media track). It freezes three named
Solana token cohorts, maps every token to the DEX *programs* it actually traded on during 24 completed hours, verifies who
owns each pool on Solana mainnet, and lets a reader switch off one or more programs to see which tokens lose every
observed active venue. Every result has a shareable URL and a downloadable share card.

![The switch: Pump.fun bonding curve switched off for the fresh-launch cohort](docs/shot-1-switch.png)

## Headline findings (frozen snapshot `2026-12-12-19h-071cc0aa`)

Window: 24 completed UTC hours, 2026-12-11 19:00 → 2026-12-12 19:00. Activity floor $1,000 per pool unless stated.
206 mints · 5,774 sampled pools · 21 verified owner programs · 3,520 CoinGecko API calls · 66 Solana RPC calls.

| Cohort | Mints with an active market | On a single program | Worst single switch | Worst pair |
|---|---|---|---|---|
| Fresh launches (seed pool 24–72h old, 60 mints) | 40 | 36 (90%) | Pump.fun bonding curve: 17 of 40 go dark (43%) | + PumpSwap AMM: 31 of 40 (78%) |
| Trending now (CoinGecko trending pools, 50 mints) | 50 | 9 (18%) | PumpSwap AMM: 6 of 50 (12%) | + Meteora DLMM: 14 of 50 (28%) |
| Listed memes #101–200 (Solana Meme category, 100 mints) | 64 | 53 (83%) | PumpSwap AMM: 21 of 64 (33%) | + Raydium AMM v4: 39 of 64 (61%) |

- **The long tail is one program deep.** Even CoinGecko-listed Solana memes ranked 101–200 mostly trade on a single
  program (83% at $1,000). Trending tokens are the exception (62% have three or more programs).
- **Brands are not programs.** Three launchpad brands in CoinGecko's data (StonkFun, Raydium Launchlab, letsbonk.fun) all
  run on one program, Raydium LaunchLab. CoinGecko's "Meteora" label covers two programs (DLMM and DAMM v1), and "Raydium"
  covers two (AMM v4 and CPMM). Blackout switches programs, because a program is what fails, upgrades or pauses as one unit.
- **The floor matters, so it is a toggle.** At $100 the worst switch for listed memes is Raydium AMM v4 (29 of 85); at
  $10,000 it is PumpSwap AMM (14 of 23).
- **Discovery depth checked.** For the 104 mints whose first page of top pools was full, we also read pages 2–3
  (3,303 more pools, 327 of them with at least $100 of volume). No dark/lit outcome changed in any single-program scenario.

These are bounded-sample counterfactuals. "Loses every observed active venue" means no pool in our sample cleared the
floor outside the switched-off programs. It is **not** a claim that a token cannot be bought or sold, and it is not a
forecast of an outage. Mints marked † in the matrix have incomplete discovery (still a full third page) or excluded pools.

## Run it

Requirements: Node 20+.

```bash
npm install
npm run dev        # http://localhost:5173 – uses the frozen dataset in public/data/
npm run build      # static site in dist/ (Vite base './', deploy dist/ to GitHub Pages as is)
npm run preview    # serve dist/ locally
npm test           # smoke test over the frozen dataset (add -- --live for on-chain re-verification)
```

The site is fully static. It never calls CoinGecko and never sees an API key; it loads `public/data/latest.json` and
the snapshot it points to. URL state: `?snapshot=<id>&cohort=fresh|trending|listed&floor=100|1000|10000&off=<program ids, comma separated>|none`.

### Rebuild the dataset

```bash
cp .env.example .env          # add COINGECKO_PRO_API_KEY (server-side only)
npm run refresh               # select fresh cohorts and collect everything (about 20–30 min, ~3.5k API calls)
npm run refresh -- public/data/<id>.json            # same cohorts (same mints), new window
npm run refresh -- --deepen public/data/<id>.json   # read pages 2–3 for mints whose first page was full
```

Each run writes `public/data/<window-end>-<sha256>.json` and repoints `latest.json`. The key is read from `.env`
(gitignored) and is never written to the dataset; `npm test` scans `public/` and `dist/` for it.

## How the CoinGecko API is used

All market data comes from the CoinGecko Pro API (`scripts/refresh.mjs`):

| Step | Endpoint |
|---|---|
| Fresh-launch cohort | `/onchain/pools/megafilter` (network solana, pools created 24–72h ago, three 24h volume bands) |
| Trending cohort | `/onchain/networks/solana/trending_pools?duration=24h` (pages 1–5) |
| Listed cohort | `/coins/markets?category=solana-meme-coins` (ranks 101–200) + `/coins/list?include_platform=true` (Solana mint) |
| Venue discovery | `/onchain/networks/solana/tokens/{mint}/pools?include=dex` (page 1, pages 2–3 when full) |
| Activity rule | `/onchain/networks/solana/pools/{pool}/ohlcv/hour` (aggregate 1, 24 completed hours, empty intervals included, USD) |

Activity rule: a pool is an *observed active venue* for a mint when the sum of its hourly USD volume over the 24
completed hours reaches the selected floor. The DEX labels shown in the "Brands are not programs" table are CoinGecko's.
"Data by CoinGecko API" is shown in the masthead, the footer, the evidence dialogs and on every share card.

## How Solana is used

Solana is the subject and the verifier. For every sampled pool the collector reads Solana **mainnet** (read-only,
finalized `getMultipleAccounts`, genesis hash checked) and records:

- the **owner program** of the pool account, which must be an executable program; the switch operates on these program ids;
- an **on-chain mint link**: the mint's 32 bytes must appear in the pool account data, or, for Pump.fun bonding curves
  (which do not store the mint), the pool address must equal the `["bonding-curve", mint]` PDA; pools that fail are excluded;
- the Pump.fun bonding curve `complete` flag, the finalized slot, and each mint's token program (126 of 206 mints are Token-2022).

Every pool, owner program and mint links to Solana Explorer from the evidence dialog. `npm test -- --live` re-reads a
sample of pool accounts with `getAccountInfo` and checks the owner is unchanged. No transactions are sent and no
wallet is needed: Blackout is a read-only analysis of on-chain market structure.

## What is new

Built from scratch during the hackathon (from 1 Dec 2026). Pool-concentration tools measure one pool or one token at a
time. Blackout removes an entire execution dependency, a verified owner program, across a whole frozen cohort and
publishes the counterfactual with its denominator, its activity floor and its discovery gaps.

## Screenshots

| | |
|---|---|
| ![Hero](docs/shot-0-hero.png) | ![Findings](docs/shot-2-findings.png) |
| ![Mint evidence with Solana Explorer links](docs/shot-3-evidence.png) | ![Share card](docs/share-card.png) |

Capture again with `npm run build && npm run preview -- --port 4391 --host 127.0.0.1` and
`node scripts/screenshots.mjs http://127.0.0.1:4391/` (uses the local Google Chrome).

## Files

- `index.html`, `main.js`, `style.css` – the story (no framework)
- `model.js` – the pure analysis (activity rule, switch, depth), shared by the site and the smoke test
- `scripts/refresh.mjs` – the collector (CoinGecko + Solana RPC), server-side only
- `scripts/smoke.mjs` – dataset checks; output in `docs/smoke-output.txt`
- `public/data/` – the frozen dataset
- `docs/` – screenshots, `demo.md` (video script), `SUBMISSION.md`

## Limitations

- Bounded sample: CoinGecko top pools (up to three pages), so unindexed venues, order books and aggregator routes are outside it.
- One 24-hour window; outcomes move with the market. The dataset is frozen so every shared link is reproducible.
- The switch removes a program's pools; it does not model upstream dependencies (oracles, RPC, routers) or liquidity migration.
- No LLM is used. All copy on the page is computed deterministically from the dataset.
