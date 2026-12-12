# Blackout – demo script (2:10 total)

Serve the build first: `npm run build && npm run preview -- --port 4391 --host 127.0.0.1`. Viewport 1440×900.
All numbers come from the frozen snapshot `2026-12-12-19h-071cc0aa` (floor $1,000 unless stated). Selectors are
stable ids/attributes in `index.html` / `src/main.ts`.

| # | Time | On-screen action | Caption (≤ 12 words) |
|---|---|---|---|
| 1 | 0:00–0:12 | Open `/`. Hold on the hero headline and lede, then scroll to `#switch`. | Switch off one Solana DEX. Watch the long tail go dark. |
| 2 | 0:12–0:30 | Default state: Fresh launches, Pump.fun bonding curve OFF. Tiles show 17 dark, big number `17/40`. Hover a dark tile. | Fresh launches: Pump.fun bonding curve off, 17 of 40 go dark. |
| 3 | 0:30–0:45 | Click `[data-program="pAMMBay6oceH9fJKBRHGP5D4bD4sWpmSwMn52FMfXEA"]` (PumpSwap AMM). Number animates to `31/40`. | Add PumpSwap too: 31 of 40 lose every observed venue. |
| 4 | 0:45–1:02 | Click `[data-cohort="listed"]` (default switch PumpSwap AMM, `21/64`), then click `[data-program="675kPX9MHTjS2zt1qfr1NYHuzeLXfQM9H24wFSUt1Mp8"]` (Raydium AMM v4): `39/64`. | Even listed memes #101–200: two programs darken 39 of 64. |
| 5 | 1:02–1:15 | Click `[data-cohort="trending"]` (`6/50`). Scroll to `#findings`, hold on the depth bar chart. | Trending tokens differ: 62% trade on three or more programs. |
| 6 | 1:15–1:28 | Back at `#switch`, click `[data-floor="100"]`, then `[data-floor="10000"]`; headline and tiles recompute. | Change the activity floor; every number recomputes from hourly candles. |
| 7 | 1:28–1:45 | Open `/?cohort=fresh&floor=1000`, scroll to `#matrix`, click the first `.badge.lost` row's `[data-mint]`. Evidence dialog: owner program, bonding-curve PDA link, finalized slot, Explorer links. | Every pool's owner program verified on Solana mainnet, linked to Explorer. |
| 8 | 1:45–1:58 | Close dialog, scroll to the "Brands are not programs" table (Raydium LaunchLab row with StonkFun, Raydium Launchlab, letsbonk.fun). | Three launchpad brands, one program. Brands are not programs. |
| 9 | 1:58–2:10 | Scroll to top, click `#share`: share card preview, link with URL state, Copy link. | Share any scenario as link and card. Data by CoinGecko API. |

Notes for the recorder
- Beat 2 is the default URL state (`off` = the single worst program for the cohort), so a plain `/` load works.
- Do not say "cannot be sold" or "outage": the story is a bounded-sample counterfactual.
- Terminal B-roll (optional, beat 7): `npm test -- --live` prints the live `getAccountInfo` owner checks (see `docs/smoke-output.txt`).
