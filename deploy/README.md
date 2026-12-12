# Deploying blackoutd

`blackoutd` keeps Blackout's dataset live on the VPS: it re-runs the collector on a schedule that fits the CoinGecko
key's monthly credit and serves the snapshots to the site at `https://api.channguyen.io.vn/blackout/`.

    GET /blackout/latest.json          latest snapshot id, kind (full | light | frozen), window, stored snapshots
    GET /blackout/snapshots/<id>.json  one snapshot: gzip, ETag, Cache-Control immutable, CORS for the site origins
    GET /blackout/healthz              age of the latest snapshot, last runs, schedule, calls used this month

It spends no money and holds no wallet: CoinGecko reads plus read-only Solana mainnet calls (`getGenesisHash`,
`getMultipleAccounts`).

## Install

    make build-linux                                   # backend/bin/blackoutd-linux-amd64 (static)
    ssh vps 'sudo useradd --system --home /var/lib/blackout --shell /usr/sbin/nologin blackout;
             sudo mkdir -p /opt/blackout/bin /opt/blackout/frozen /etc/blackout'
    scp backend/bin/blackoutd-linux-amd64 vps:/opt/blackout/bin/blackoutd
    scp public/data/2026-12-12-19h-071cc0aa.json vps:/opt/blackout/frozen/
    scp deploy/blackoutd.service vps:/etc/systemd/system/
    scp deploy/blackout.env.example vps:/etc/blackout/blackout.env    # then fill in the key; chmod 600
    ssh vps 'sudo systemctl daemon-reload && sudo systemctl enable --now blackoutd && journalctl -u blackoutd -f'

The journal shows the key's plan and the chosen schedule at startup. Add `deploy/Caddyfile`'s `handle /blackout/*` to the `api.channguyen.io.vn` site and `caddy reload`.

On first start the store holds only the frozen 2026-12-12 snapshot, so `latest.json` serves it until the first
refresh publishes. A full refresh is due immediately; it first checks the RPC's genesis hash, so a blocked or wrong
RPC costs one RPC call and no CoinGecko calls. Light refreshes need no RPC.

Check: `curl -s https://api.channguyen.io.vn/blackout/healthz` and
`curl -sI -H 'Origin: https://blackout.channguyen.io.vn' https://api.channguyen.io.vn/blackout/latest.json`.

One-off runs (same environment): `blackoutd -once full`, `blackoutd -once light`, `blackoutd -plan`.

## Schedule and budget

Before planning and before every run, blackoutd reads the key's plan from CoinGecko `GET /key` (one call). With
`BLACKOUT_FULL_EVERY=auto` and `BLACKOUT_LIGHT_EVERY=auto` it picks the freshest cadence whose projected monthly calls
stay under `BLACKOUT_BUDGET_FRACTION` (default 50%) of `monthly_call_credit`, using the measured cost of the last
full run (3,600 before the first) and the light cost of the current base:

| run   | what                                                                                  | CoinGecko calls |
|-------|---------------------------------------------------------------------------------------|-----------------|
| full  | re-select cohorts, discover pools, verify owners on mainnet, 24h hourly candles        | ~3,600 (+~70 RPC) |
| light | re-read 24h hourly candles of the base's pools with ≥ $100 in its window; carry the rest | ~1,000 (0 RPC)  |

With the key in use (500,000 calls/month on 2026-12-12) that is full every 24 h plus light every 6 h: ~200,000
calls/month, 40% of the credit, 80% of Blackout's half. An hourly light refresh would cost ~810,000/month and does not
fit this plan. A light refresh keeps the base's cohorts: the "fresh launches" cohort (pools created 24–72 h before the
full run) ages between full runs, and much of its activity is the launch hour, which leaves the window first. Each run logs its calls and Blackout's month-to-date total; a run is skipped when it would take
Blackout past its share or the key past its remaining credit. Counters persist in `/var/lib/blackout/state.json`.

## Safety

Snapshots are validated (schema 2, mainnet genesis, a 24-completed-hour window, id = sha256 of the content) and
published atomically: temp file, fsync, rename, then `latest.json`, then an in-memory swap. A failed, partial (light
runs with more than 5% failed pools) or invalid run leaves the previous latest in place. The frozen snapshot is
never pruned; the newest `BLACKOUT_KEEP` collected snapshots are kept.
