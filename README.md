# Blackout

**Switch off one Solana DEX. Watch the long tail go dark.**

**Site:** https://blackout.channguyen.io.vn · https://kongou2002.github.io/blackout/ · Data by CoinGecko API

**What is live.** The site opens in *Live* mode: it loads the latest snapshot from `blackoutd`, a Go service on our VPS
(`https://api.channguyen.io.vn/blackout/latest.json`), and shows its age ("updated 23 min ago"). `blackoutd` re-runs the
collector on a schedule that fits the CoinGecko key's monthly credit: a full refresh (new cohorts, pools, on-chain owner
checks, candles) every 24 h and a light refresh (fresh hourly candles for the active pools) every 6 h. The frozen
2026-12-12 snapshot behind the findings below and the demo video stays selectable in the *Data* picker
(`?snapshot=2026-12-12-19h-071cc0aa`) and is bundled with the site, which falls back to it, with a notice, whenever the
API is unreachable. Status at this commit: `blackoutd` is built and tested and a light refresh has run against the live
API from the build machine; its VPS deployment follows `deploy/README.md`.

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

## Stack

- **Site:** static Vite + TypeScript (`strict`), no framework: `index.html`, `style.css`, `src/main.ts` (story, URL state,
  share card), `src/model.ts` (the pure analysis), `src/types.ts` (dataset types, mirroring the Go structs).
- **Backend:** one Go module in `backend/` (Go 1.27, stdlib + `gagliardetto/solana-go` for the PDA check and
  `golang.org/x/text/collate` for JS-compatible name ordering): `cmd/refresh` (the collector, server-side only),
  `cmd/smoke` (dataset checks) and `cmd/blackoutd` (the live service: scheduled refreshes, snapshot store, HTTP API).
  The site is static; the only server is `blackoutd`, which holds the CoinGecko key.

## Run it

Requirements: Node 20+ and Go 1.27+.

```bash
npm install
npm run dev        # http://localhost:5173 – Live mode (falls back to the frozen dataset in public/data/)
npm run build      # tsc --noEmit + static site in dist/ (Vite base './', deploy dist/ to GitHub Pages as is)
npm run preview    # serve dist/ locally
npm test           # TS typecheck + model golden, Go vet + tests (incl. JS/Go parity), dataset smoke test
npm test -- --live # same, plus read-only on-chain owner re-verification (getAccountInfo)
```

`make test`, `make build`, `make build-linux` (static `linux/amd64` binaries in `backend/bin/`, including
`blackoutd-linux-amd64`), `make parity` and `make smoke-live` do the same through the Makefile. `make serve` runs
`blackoutd` locally (serve only) for `npm run dev`; build with `VITE_BLACKOUT_API=http://127.0.0.1:4180/blackout` to
point the site at it.

The site never calls CoinGecko and never sees an API key. `?snapshot=live` (the default) loads the API's
`latest.json` and the snapshot it names; `?snapshot=<id>` loads that snapshot from the site bundle (the frozen one) or
the API archive. Shared links pin the snapshot id. URL state:
`?snapshot=live|<id>&cohort=fresh|trending|listed&floor=100|1000|10000&off=<program ids, comma separated>|none`.

### The live service (`blackoutd`)

`backend/cmd/blackoutd` serves `GET /blackout/latest.json`, `/blackout/snapshots/<id>.json` (gzip, ETag, immutable
caching, CORS for the two site origins) and `/blackout/healthz`, and refreshes the store on a schedule:

- **Budget.** It reads the key's plan from CoinGecko `GET /key` and picks the freshest cadence whose projected calls stay
  under half of `monthly_call_credit` (`BLACKOUT_BUDGET_FRACTION`). On 2026-12-12 the key had 500,000 calls/month:
  a full run costs ~3,600 calls and a light run ~1,016, so the plan is full every 24 h + light every 6 h, ~200,000
  calls/month (40% of the credit). Hourly light refreshes (~810,000/month) do not fit. Cadences are configurable
  (`BLACKOUT_FULL_EVERY`, `BLACKOUT_LIGHT_EVERY`: `auto`, a duration, or `off`); every run logs the calls it used and
  Blackout's month-to-date total, and a run that would exceed the share is skipped.
- **Light refresh** (`refresh -light <snapshot>` / `blackoutd -once light`): moves the 24-hour window to the last
  completed hour and re-reads hourly candles for the base snapshot's pools with at least $100 in its window; cohorts,
  pools and owners stay as verified in the base, quieter pools carry their candles (`carried: true`), and the snapshot
  records `refresh: {kind: "light", base, …}`. No RPC calls.
- **Store.** Snapshots are validated (schema 2, mainnet genesis, 24-hour window, id = content hash) and published
  atomically (temp file, fsync, rename, then `latest.json`, then an in-memory swap). A failed or invalid run keeps the
  previous latest; with nothing collected yet `latest.json` serves the frozen snapshot. The newest 28 collected
  snapshots and the frozen one are kept.
- **RPC.** Full runs read Solana from `SOLANA_RPC_URL` after a genesis-hash preflight (so a blocked RPC costs no
  CoinGecko calls).

Deployment (systemd unit, env template, Caddy snippet, runbook): `deploy/`.

### Rebuild the dataset

```bash
cp .env.example .env          # add COINGECKO_PRO_API_KEY (server-side only)
npm run refresh               # select fresh cohorts and collect everything (about 20–30 min, ~3.5k API calls)
npm run refresh -- public/data/<id>.json            # same cohorts (same mints), new window
npm run refresh -- --deepen public/data/<id>.json   # read pages 2–3 for mints whose first page was full
npm run refresh -- -keep-latest                     # write a new snapshot but leave latest.json alone
```

`npm run refresh` builds and runs `backend/bin/refresh` (flags go before the snapshot path; `-h` lists them, including
`-max-mints N` for a bounded run and `-replay <recording>` for an offline run). Each run writes
`public/data/<window-end>-<sha256>.json` and repoints `latest.json` unless `-keep-latest` is given. The key is read
from the environment or `.env` (gitignored) and is never written to the dataset; `npm test` scans `public/` and `dist/`
for it. Solana reads go to `SOLANA_RPC_URL` (default `https://api.mainnet-beta.solana.com`; the genesis hash is
checked). During the port the public endpoint answered the Go client with 403 "Your IP or provider is blocked", so a
live run may need `SOLANA_RPC_URL` set to another mainnet-beta RPC.

### Verify (JS → Go/TS port)

The collector, the smoke test and the model were ported from JavaScript under a parity rule:

- **Collector parity.** The JS collector's CoinGecko and Solana RPC responses were recorded on live data for bounded runs
  (10 mints per cohort) and replayed through both implementations. `backend/testdata/parity/` holds four scenarios:
  `select` (fresh cohorts: Megafilter, trending pools, Solana Meme category + `/coins/list?include_platform=true`),
  `reuse` (cohorts of the frozen snapshot), `deepen` (pages 2–3) and `negative` (injected 404s, a duplicated and a
  negative candle, a non-JSON body, a missing pool account). `go test` requires the Go output to be **byte-identical**
  to the JS output (so also identical after canonical key ordering, with the same sha256-based id), the same
  `latest.json`, and exactly the same set of requests (URLs and RPC bodies). The capture harness (`parity/*.mjs`, run
  against `scripts/refresh.mjs`) is in commit `d611e64`; it was removed with the JS collector.
- **Model parity.** `backend/testdata/headlines.json` holds every number the JS model produced over the frozen snapshot
  (all cohorts and floors: baseline, depth, lead program, single and best-pair switches, per-program and per-mint
  results). Both `src/model.ts` (`test/model.test.ts`) and `backend/internal/model` must reproduce it, plus the headline
  figures above. The Go smoke test must print exactly the JS smoke test's lines.
- **UI parity.** The TS build was compared with the JS build in headless Chrome over 19 steps (default load, switches,
  cohorts, floors, filters, pair links, evidence and share dialogs, explicit and missing snapshots): identical DOM,
  identical share-card PNG and an identical full-page screenshot.

## How the CoinGecko API is used

All market data comes from the CoinGecko Pro API (`backend/internal/collector`, run by `npm run refresh`):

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
`npm run screenshots -- http://127.0.0.1:4391/` (uses the local Google Chrome).

## Files

- `index.html`, `style.css`, `src/main.ts` – the story (no framework)
- `src/model.ts` – the pure analysis (activity rule, switch, depth); `src/types.ts` – the dataset types
- `backend/cmd/refresh` – the collector (CoinGecko + Solana RPC), server-side only
- `backend/cmd/blackoutd` – the live service; `deploy/` – its systemd unit, env template, Caddy snippet and runbook
- `backend/cmd/smoke` – dataset checks (`docs/smoke-output.txt` is a `--live` run, captured before the port)
- `backend/internal/` – `collector` (full and light runs), `store` (validated, atomic snapshot store), `service` (HTTP
  API, scheduler, CoinGecko budget), `model` (Go port of the analysis), `jsjson` (JSON with JavaScript semantics)
- `backend/testdata/` – parity recordings and golden outputs; `test/` – TS model tests
- `src/live.ts` – where the page's snapshot comes from (live API, bundle, archive) and the fallbacks
- `public/data/` – the frozen dataset (bundled with the site)
- `docs/` – screenshots, `demo.md` (video script), `SUBMISSION.md`

## Limitations

- Bounded sample: CoinGecko top pools (up to three pages), so unindexed venues, order books and aggregator routes are outside it.
- One 24-hour window per snapshot; outcomes move with the market. Shared links pin a snapshot id; the frozen snapshot
  is permanent, live snapshots are kept while they are among the newest 28 (about a week), after which a link falls
  back to the live data with a notice.
- Light refreshes keep the base's cohorts. The fresh-launch cohort (pools created 24–72 h before the full run) ages
  until the next full run, and much of its volume is the launch hour, the first to leave the window: one hour after the
  frozen snapshot, its $1,000-floor baseline fell from 40 mints to 8.
- The switch removes a program's pools; it does not model upstream dependencies (oracles, RPC, routers) or liquidity migration.
- No LLM is used. All copy on the page is computed deterministically from the dataset.
