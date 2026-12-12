package collector

import (
	"errors"
	"fmt"
	"os"
	"time"

	"blackout/backend/internal/jsjson"
)

// LightOptions controls a light refresh.
type LightOptions struct {
	// MinUSD selects the pools whose hourly candles are re-read: those whose summed volume in the base snapshot's
	// window reached MinUSD (default 100, the lowest activity floor). Other pools are carried: they keep the
	// candles of the base window that fall inside the new window, and are marked "carried": true.
	MinUSD float64
}

// Light re-reads only the completed hourly candles of already-known, already-verified pools and moves the window to
// the latest 24 completed hours. Cohorts, tokens, pools, owner programs and mint links are copied from base (a full
// snapshot); no Solana RPC call is made. Cost: one CoinGecko call per selected pool.
//
// The result is a schema-2 snapshot (the site reads it unchanged) with an extra "refresh" member:
// {"kind":"light","base":<base id>,"baseCapturedAt":…,"minUsd":…,"refreshedPools":n,"carriedPools":m}.
// "calls" holds this run's calls. A light snapshot is never used as the base of another light refresh.
func Light(cfg Config, basePath string, opts LightOptions) (*Result, error) {
	r, err := newRunner(cfg)
	if err != nil {
		return nil, err
	}
	if opts.MinUSD <= 0 {
		opts.MinUSD = 100
	}
	base, err := readSnapshot(basePath)
	if err != nil {
		return nil, err
	}
	if jsjson.Truthy(base.Get("refresh")) {
		return nil, errors.New("light refresh needs a full snapshot as its base")
	}
	now := r.cfg.Now().UTC().Truncate(time.Millisecond)
	r.setWindow(now)
	baseStart, baseEnd := jsjson.ToNumber(base.Get("start")), jsjson.ToNumber(base.Get("end"))
	if r.end <= baseEnd {
		return nil, ErrUpToDate
	}
	pools, ok := base.Get("pools").(*jsjson.Object)
	if !ok {
		return nil, errors.New("base snapshot has no pools")
	}
	// Deep copy through JSON so the base object is never mutated.
	copied, err := jsjson.Parse(jsjson.Stringify(pools))
	if err != nil {
		return nil, err
	}
	pools = copied.(*jsjson.Object)
	var targets, carried []*jsjson.Object
	for _, k := range pools.Keys() {
		p := pools.Get(k).(*jsjson.Object)
		if jsjson.Truthy(p.Get("error")) || jsjson.Truthy(p.Get("skipped")) {
			continue
		}
		rows, _ := p.Get("candles").([]any)
		sum := 0.0
		for _, row := range rows {
			if t := jsjson.ToNumber(jsjson.At(row, 0)); t >= baseStart && t < baseEnd {
				sum += jsjson.ToNumber(jsjson.At(row, 1))
			}
		}
		if sum >= opts.MinUSD {
			targets = append(targets, p)
		} else {
			carried = append(carried, p)
		}
	}
	r.logf("Light refresh of %s: window %s → %s; re-reading %d pools (≥ $%s in the base window), carrying %d",
		base.Get("id"), isoString(time.Unix(int64(r.start), 0)), isoString(time.Unix(int64(r.end), 0)),
		len(targets), jsjson.NumberString(opts.MinUSD), len(carried))
	results := mapLimited(r, targets, "ohlcv", func(pool *jsjson.Object) candleResult { return r.fetchCandles(pool) })
	failed := 0
	for i, pool := range targets {
		if results[i].err != nil {
			failed++
			pool.Delete("candles")
			pool.Set("error", "Hourly OHLCV unavailable")
			r.logf("%v %s", pool.Get("address"), results[i].err)
			continue
		}
		pool.Set("candles", results[i].rows)
	}
	for _, pool := range carried {
		rows, _ := pool.Get("candles").([]any)
		kept := []any{}
		for _, row := range rows {
			if t := jsjson.ToNumber(jsjson.At(row, 0)); t >= r.start && t < r.end {
				kept = append(kept, row)
			}
		}
		pool.Set("candles", kept)
		pool.Set("carried", true)
	}

	snapshot := jsjson.NewObject()
	for _, k := range base.Keys() {
		if k != "id" {
			snapshot.Set(k, base.Get(k))
		}
	}
	snapshot.Set("capturedAt", isoString(r.cfg.Now().UTC().Truncate(time.Millisecond)))
	snapshot.Set("start", r.start)
	snapshot.Set("end", r.end)
	snapshot.Set("calls", jsjson.Obj("coingecko", float64(r.cgCalls.Load()), "rpc", float64(r.rpcCalls.Load())))
	snapshot.Set("pools", pools)
	snapshot.Set("refresh", jsjson.Obj("kind", "light", "base", base.Get("id"), "baseCapturedAt", base.Get("capturedAt"),
		"minUsd", opts.MinUSD, "refreshedPools", float64(len(targets)), "carriedPools", float64(len(carried))))
	id, path, out, err := writeSnapshot(r.cfg, snapshot, r.end)
	if err != nil {
		return nil, err
	}
	summary := fmt.Sprintf("%s · light refresh of %v · %d pools re-read (%d failed) · %d carried · %d CoinGecko calls · 0 RPC calls",
		id, base.Get("id"), len(targets), failed, len(carried), r.cgCalls.Load())
	r.logf("%s", summary)
	return &Result{ID: id, Path: path, JSON: out, Summary: summary, CoinGecko: int(r.cgCalls.Load()),
		Failed: failed, Requested: len(targets)}, nil
}

// ErrUpToDate means the newest completed window is the one the base already covers.
var ErrUpToDate = errors.New("window has not advanced since the base snapshot")

// LightTargets counts the pools a light refresh of this snapshot would re-read (its CoinGecko cost).
func LightTargets(path string, minUSD float64) (int, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	return lightTargetsBytes(raw, minUSD)
}

func lightTargetsBytes(raw []byte, minUSD float64) (int, error) {
	v, err := jsjson.Parse(raw)
	if err != nil {
		return 0, err
	}
	start, end := jsjson.ToNumber(jsjson.At(v, "start")), jsjson.ToNumber(jsjson.At(v, "end"))
	pools, ok := jsjson.At(v, "pools").(*jsjson.Object)
	if !ok {
		return 0, errors.New("no pools")
	}
	if minUSD <= 0 {
		minUSD = 100
	}
	n := 0
	for _, k := range pools.Keys() {
		p := pools.Get(k)
		if jsjson.Truthy(jsjson.At(p, "error")) || jsjson.Truthy(jsjson.At(p, "skipped")) {
			continue
		}
		rows, _ := jsjson.At(p, "candles").([]any)
		sum := 0.0
		for _, row := range rows {
			if t := jsjson.ToNumber(jsjson.At(row, 0)); t >= start && t < end {
				sum += jsjson.ToNumber(jsjson.At(row, 1))
			}
		}
		if sum >= minUSD {
			n++
		}
	}
	return n, nil
}

// CheckRPC confirms the configured Solana RPC answers getGenesisHash with mainnet-beta's hash (one read-only call).
func CheckRPC(cfg Config) error {
	if cfg.APIKey == "" {
		cfg.APIKey = "unused"
	}
	r, err := newRunner(cfg)
	if err != nil {
		return err
	}
	genesis, err := r.rpc("getGenesisHash", []any{})
	if err != nil {
		return err
	}
	if genesis != mainnet {
		return errors.New("SOLANA_RPC_URL must point to Solana mainnet-beta")
	}
	return nil
}
