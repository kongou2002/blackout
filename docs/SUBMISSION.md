# Blackout – submission notes

**Track:** Analytics, Data & Media

**One-line pitch:** Switch off one Solana DEX program and watch the long tail go dark: an interactive, shareable data
story over frozen token cohorts, with every pool's owner program verified on Solana mainnet.

**Live app:** https://blackout.channguyen.io.vn · https://kongou2002.github.io/blackout/ · **Repo:** https://github.com/kongou2002/blackout · **Video:** script in `docs/demo.md`.

**Live data.** The site opens in Live mode, reading the latest snapshot from `blackoutd` (our Go service at
`https://api.channguyen.io.vn/blackout/`) with an "updated N min ago" badge. `blackoutd` refreshes on a CoinGecko-budgeted
schedule: a full collector run every 24 h and a light candle refresh every 6 h, ~200,000 calls/month, under half of the
key's 500,000 monthly credit (read from `GET /key`). The frozen snapshot below, used by the video, stays selectable and
is bundled with the site, which falls back to it when the API is unreachable. Status at this commit: the service is
built and tested and one light refresh ran against the live CoinGecko API; VPS deployment per `deploy/README.md`.

## What a reader learns

From snapshot `2026-12-12-19h-071cc0aa` (24 completed hours to 2026-12-12 19:00 UTC, $1,000 floor per pool):

- 90% of fresh launches and 83% of listed Solana memes ranked 101–200 that had an active market traded on a **single
  program**; only 18% of trending tokens did.
- Switching off the Pump.fun bonding curve darkens 17 of 40 fresh launches; adding PumpSwap AMM darkens 31 of 40.
  For listed memes #101–200, PumpSwap AMM plus Raydium AMM v4 darken 39 of 64.
- Brands are not programs: StonkFun, Raydium Launchlab and letsbonk.fun pools all belong to the Raydium LaunchLab program;
  CoinGecko's "Meteora" and "Raydium" labels each span two programs.

All bounded-sample counterfactuals: "loses every observed active venue", never "cannot be traded".

**Stack:** static Vite + TypeScript (strict) site; Go collector, smoke test and live service (`blackoutd`) in `backend/`. The port from JavaScript
is verified byte for byte: the Go collector reproduces the JS collector's output exactly on recorded CoinGecko and
Solana responses, and the TS and Go models reproduce every headline number of the frozen snapshot.

## CoinGecko's role

CoinGecko is the whole market side of the story: cohort selection (onchain Megafilter, trending pools, coin categories
with `include_platform` mapping), venue discovery (token top pools with DEX labels), and the activity rule (hourly pool
OHLCV over 24 completed hours). 3,520 Pro API calls built the frozen dataset. The key stays server-side in the Go
collector and `blackoutd`; the site only reads snapshot JSON (from the API or its bundle). Live refreshes spend ~3,600
calls per full run and ~1,000 per light run (only the hourly candles of pools active in the base snapshot). "Data by CoinGecko API" appears wherever data is shown.

## Solana use

Every sampled pool account (5,774) is read on Solana mainnet (finalized `getMultipleAccounts`, genesis hash checked).
The owner must be an executable program; the program id is the switch. Each mint is linked to its pool on chain (mint
bytes in the account data, or the Pump.fun `bonding-curve` PDA). Pools, programs and mints link to Solana Explorer.
`npm test -- --live` re-verifies a sample with `getAccountInfo`. Read-only: no transactions, no wallet.

## Feedback on the CoinGecko API (honest, specific)

- **Pool → program id is missing.** The `dex` relationship gives a label, not the on-chain program. Our data shows why that
  matters: three launchpad labels share one program, and the "Meteora" and "Raydium" labels each cover two programs.
  An `owner_program` (or `program_id`) attribute on onchain pools would remove the RPC step for most users.
- **One OHLCV call per pool is the main cost.** About 3,100 of our 3,520 calls were `/pools/{pool}/ohlcv/hour`. A batched
  OHLCV endpoint (several pools, same timeframe) or a `volume_usd` for a given completed window would help a lot.
- **Token pools page size is fixed at 20.** Mints with a full first page needed up to two more pages, and the deeper pages
  were dominated by zero-volume pools (2,658 of 3,303 reported no rolling 24h volume). A `min_volume_usd` filter or a
  larger page size would save calls.
- **Category → Solana mint needs a 3.8 MB call.** Mapping `/coins/markets?category=...` to mints required
  `/coins/list?include_platform=true`. A `platforms` field on `/coins/markets` (or a platform filter) would be lighter.
- **Megafilter is excellent** for building a reproducible cohort (age window plus volume bands in one query); the
  `include=base_token` metadata saved separate token calls. Trending pools with `include=base_token` worked the same way.
- During the ~3.5k-call run the collector slowed noticeably mid-way and relied on exponential backoff; a documented
  per-endpoint rate-limit header in every response would make long batch jobs easier to pace.
