package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"blackout/backend/internal/collector"
	"blackout/backend/internal/store"
)

// Usage is CoinGecko's GET /key answer (the fields Blackout uses).
type Usage struct {
	Plan             string `json:"plan"`
	RateLimit        int    `json:"rate_limit_request_per_minute"`
	MonthlyCredit    int    `json:"monthly_call_credit"`
	MonthlyUsed      int    `json:"current_total_monthly_calls"`
	MonthlyRemaining int    `json:"current_remaining_monthly_calls"`
}

// FetchUsage calls the Pro API /key endpoint (it counts as one call).
func FetchUsage(ctx context.Context, client *http.Client, apiBase, key string) (Usage, error) {
	var u Usage
	if apiBase == "" {
		apiBase = "https://pro-api.coingecko.com/api/v3"
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", apiBase+"/key", nil)
	if err != nil {
		return u, err
	}
	req.Header.Set("x-cg-pro-api-key", key)
	req.Header.Set("accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return u, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return u, fmt.Errorf("/key HTTP %d", resp.StatusCode)
	}
	if err := json.Unmarshal(raw, &u); err != nil {
		return u, err
	}
	if u.MonthlyCredit <= 0 {
		return u, errors.New("/key returned no monthly credit")
	}
	return u, nil
}

// Plan is a refresh cadence and what it costs per 30-day month.
type Plan struct {
	FullEvery  time.Duration `json:"fullEvery"`
	LightEvery time.Duration `json:"lightEvery"` // 0 = no light refreshes
	Monthly    int           `json:"projectedMonthlyCalls"`
	Budget     int           `json:"monthlyBudget"`
}

func (p Plan) String() string {
	light := "off"
	if p.LightEvery > 0 {
		light = p.LightEvery.String()
	}
	return fmt.Sprintf("full every %s, light every %s: ~%d calls/month of a %d budget (%.0f%%)",
		p.FullEvery, light, p.Monthly, p.Budget, 100*float64(p.Monthly)/float64(max(p.Budget, 1)))
}

// Project is the monthly CoinGecko cost of a cadence: light runs that fall on a full run are not made.
func Project(full, light time.Duration, fullCost, lightCost int) int {
	month := 30 * 24 * time.Hour
	fulls := float64(month) / float64(full)
	lights := 0.0
	if light > 0 && light < full {
		lights = float64(month)/float64(light) - fulls
	}
	return int(fulls*float64(fullCost) + lights*float64(lightCost) + fulls + lights) // + one /key call per run
}

// Full runs re-select the cohorts ("fresh launches" are pools 24–72 h old), so automatic plans keep them at least
// daily; 48 h is used only when nothing else fits.
var fullChoices = []time.Duration{6 * time.Hour, 12 * time.Hour, 24 * time.Hour}

const fallbackFull = 48 * time.Hour

var lightChoices = []time.Duration{time.Hour, 2 * time.Hour, 3 * time.Hour, 4 * time.Hour, 6 * time.Hour, 8 * time.Hour, 12 * time.Hour}

// Choose picks the freshest cadence whose projected monthly cost fits the budget: the smallest staleness
// (the light interval, or the full interval without light runs), then the most frequent full refresh.
func Choose(budget, fullCost, lightCost int) (Plan, bool) {
	best, found := Plan{}, false
	better := func(p Plan) bool {
		stale := func(x Plan) time.Duration {
			if x.LightEvery > 0 && x.LightEvery < x.FullEvery {
				return x.LightEvery
			}
			return x.FullEvery
		}
		if !found {
			return true
		}
		if stale(p) != stale(best) {
			return stale(p) < stale(best)
		}
		return p.FullEvery < best.FullEvery
	}
	for _, f := range fullChoices {
		for _, l := range append([]time.Duration{0}, lightChoices...) {
			if l >= f || (l > 0 && f%l != 0) {
				continue
			}
			p := Plan{FullEvery: f, LightEvery: l, Monthly: Project(f, l, fullCost, lightCost), Budget: budget}
			if p.Monthly <= budget && better(p) {
				best, found = p, true
			}
		}
	}
	return best, found
}

// Config is the refresher's configuration (see deploy/blackout.env.example).
type Config struct {
	FullEvery, LightEvery time.Duration // 0 with Auto* = choose from the budget
	AutoFull, AutoLight   bool
	LightOff              bool
	LightMinUSD           float64
	BudgetFraction        float64 // share of the key's monthly credit Blackout may use (default 0.5)
	DefaultFullCost       int     // CoinGecko calls of a full run before one has been measured (default 3600)
	FailureLimit          float64 // reject a light snapshot when more than this share of pools failed (default 0.05)
	DataDir               string
	Collector             collector.Config // key, RPC URL, client, log
	// Redact removes secrets (the RPC URL may carry a provider key) from errors kept in state.json and /healthz.
	Redact func(string) string
}

// Run records one refresh.
type Run struct {
	Kind      string    `json:"kind"`
	Started   time.Time `json:"started"`
	Seconds   float64   `json:"seconds"`
	ID        string    `json:"id,omitempty"`
	CoinGecko int       `json:"coingeckoCalls"`
	RPC       int       `json:"rpcCalls"`
	Error     string    `json:"error,omitempty"`
	Skipped   string    `json:"skipped,omitempty"`
}

// State persists across restarts in <data>/state.json.
type State struct {
	Month         string    `json:"month"`         // UTC yyyy-mm the counter belongs to
	MonthCalls    int       `json:"monthCalls"`    // CoinGecko calls Blackout made this month
	LastFull      time.Time `json:"lastFull"`      // last successful full refresh
	LastFullTry   time.Time `json:"lastFullTry"`   // last attempt (success or not)
	LastLight     time.Time `json:"lastLight"`     // last successful light refresh
	LastLightTry  time.Time `json:"lastLightTry"`  // last attempt
	LastFullCalls int       `json:"lastFullCalls"` // measured cost of the last full refresh
	Runs          []Run     `json:"runs"`          // newest last, at most 50
}

// Refresher runs full and light refreshes into the store on a budgeted schedule.
type Refresher struct {
	cfg   Config
	store *store.Store
	logf  func(format string, a ...any)
	now   func() time.Time

	// Injected for tests.
	FullRun  func(cfg collector.Config) (*collector.Result, error)
	CheckRPC func(cfg collector.Config) error
	LightRun func(cfg collector.Config, base string, opts collector.LightOptions) (*collector.Result, error)
	Usage    func() (Usage, error)

	mu    sync.Mutex
	state State
	plan  Plan
	usage Usage
}

// NewRefresher loads state.json and returns a refresher.
func NewRefresher(cfg Config, s *store.Store, logf func(string, ...any), now func() time.Time) *Refresher {
	if cfg.BudgetFraction <= 0 {
		cfg.BudgetFraction = 0.5
	}
	if cfg.DefaultFullCost <= 0 {
		cfg.DefaultFullCost = 3600
	}
	if cfg.FailureLimit <= 0 {
		cfg.FailureLimit = 0.05
	}
	if cfg.LightMinUSD <= 0 {
		cfg.LightMinUSD = 100
	}
	if cfg.Redact == nil {
		cfg.Redact = func(s string) string { return s }
	}
	r := &Refresher{cfg: cfg, store: s, logf: logf, now: now, FullRun: collector.Run, LightRun: collector.Light, CheckRPC: collector.CheckRPC}
	r.Usage = func() (Usage, error) {
		client := cfg.Collector.Client
		if client == nil {
			client = http.DefaultClient
		}
		return FetchUsage(context.Background(), client, cfg.Collector.APIBase, cfg.Collector.APIKey)
	}
	if raw, err := os.ReadFile(r.statePath()); err == nil {
		json.Unmarshal(raw, &r.state)
	}
	return r
}

func (r *Refresher) statePath() string { return filepath.Join(r.cfg.DataDir, "state.json") }

func (r *Refresher) saveState() {
	raw, _ := json.MarshalIndent(r.state, "", " ")
	tmp := r.statePath() + ".tmp"
	if os.WriteFile(tmp, raw, 0o644) == nil {
		os.Rename(tmp, r.statePath())
	}
}

// Status is the /healthz document.
func (r *Refresher) Status() any {
	r.mu.Lock()
	defer r.mu.Unlock()
	idx := r.store.Current()
	age := 0.0
	if t, err := time.Parse(time.RFC3339, idx.Latest.CapturedAt); err == nil {
		age = r.now().Sub(t).Seconds()
	}
	runs := r.state.Runs
	if len(runs) > 10 {
		runs = runs[len(runs)-10:]
	}
	return map[string]any{
		"latest": idx.Latest.ID, "latestKind": idx.Latest.Kind, "latestAgeSeconds": int(age), "snapshots": len(idx.Order),
		"plan": r.plan, "planText": r.plan.String(), "monthCalls": r.state.MonthCalls, "month": r.state.Month,
		"keyPlan": r.usage.Plan, "keyMonthlyCredit": r.usage.MonthlyCredit, "keyMonthlyUsed": r.usage.MonthlyUsed,
		"lastFull": r.state.LastFull, "lastLight": r.state.LastLight, "runs": runs,
	}
}

// lightCost estimates a light refresh from the current base.
func (r *Refresher) lightCost() int {
	base := r.store.Current().LatestFull()
	if base == nil {
		return 0
	}
	n, err := collector.LightTargets(r.store.Path(base.ID), r.cfg.LightMinUSD)
	if err != nil {
		return 0
	}
	return n
}

func (r *Refresher) fullCost() int {
	if r.state.LastFullCalls > 0 {
		return r.state.LastFullCalls
	}
	return r.cfg.DefaultFullCost
}

// Replan reads the key's usage and fixes the cadence: configured intervals are kept (with a warning when they would
// exceed the budget); automatic ones are chosen to fit it.
func (r *Refresher) Replan() error {
	u, err := r.Usage()
	r.mu.Lock()
	defer r.mu.Unlock()
	r.countCalls(1)
	if err != nil {
		return fmt.Errorf("CoinGecko /key: %w", err)
	}
	r.usage = u
	budget := int(r.cfg.BudgetFraction * float64(u.MonthlyCredit))
	fullCost, lightCost := r.fullCost(), r.lightCost()
	plan := Plan{FullEvery: r.cfg.FullEvery, LightEvery: r.cfg.LightEvery}
	if r.cfg.LightOff {
		plan.LightEvery = 0
	}
	autoLight := r.cfg.AutoLight && !r.cfg.LightOff
	switch {
	case r.cfg.AutoFull && autoLight:
		if chosen, ok := Choose(budget, fullCost, lightCost); ok {
			plan = chosen
		} else {
			plan = Plan{FullEvery: fallbackFull}
		}
	case autoLight: // fixed full interval: the most frequent light interval that fits, else none
		plan.LightEvery = 0
		for _, l := range lightChoices {
			if l < plan.FullEvery && Project(plan.FullEvery, l, fullCost, lightCost) <= budget {
				plan.LightEvery = l
				break
			}
		}
	case r.cfg.AutoFull: // fixed (or no) light interval: the most frequent full interval that fits
		plan.FullEvery = fallbackFull
		for _, f := range fullChoices {
			if f > plan.LightEvery && Project(f, plan.LightEvery, fullCost, lightCost) <= budget {
				plan.FullEvery = f
				break
			}
		}
	}
	plan.Budget = budget
	plan.Monthly = Project(plan.FullEvery, plan.LightEvery, fullCost, lightCost)
	r.plan = plan
	r.logf("CoinGecko key plan %q: %d calls/month, %d used this month (key total), %d remaining; Blackout budget %.0f%% = %d",
		u.Plan, u.MonthlyCredit, u.MonthlyUsed, u.MonthlyRemaining, 100*r.cfg.BudgetFraction, budget)
	r.logf("cost estimates: full %d calls, light %d calls; schedule: %s", fullCost, lightCost, plan)
	if plan.Monthly > budget {
		r.logf("WARNING: the configured cadence exceeds the budget; the per-run guard will skip runs once Blackout's month-to-date calls reach it")
	}
	return nil
}

// countCalls adds to this month's counter (resetting it when the UTC month changes). Caller holds mu.
func (r *Refresher) countCalls(n int) {
	month := r.now().UTC().Format("2006-01")
	if r.state.Month != month {
		r.state.Month, r.state.MonthCalls = month, 0
	}
	r.state.MonthCalls += n
}

// Due reports which refresh (if any) should run now.
func (r *Refresher) Due() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	// After a failed attempt wait before retrying: a failed full run can have spent most of its ~3,600 calls, a
	// rejected light run all of its ~1,000. (A failed RPC preflight spends none.)
	const fullRetry, lightRetry = 3 * time.Hour, time.Hour
	if r.plan.FullEvery > 0 && now.Sub(r.state.LastFull) >= r.plan.FullEvery && now.Sub(r.state.LastFullTry) >= fullRetry {
		return "full"
	}
	if r.plan.LightEvery > 0 {
		last := r.state.LastLight
		if r.state.LastFull.After(last) {
			last = r.state.LastFull
		}
		if now.Sub(last) >= r.plan.LightEvery && now.Sub(r.state.LastLightTry) >= lightRetry {
			return "light"
		}
	}
	return ""
}

// RunOnce performs one refresh of the given kind ("full" or "light"), publishing on success. A failed or rejected
// run leaves the store (and so the served latest snapshot) unchanged.
func (r *Refresher) RunOnce(kind string) Run {
	run := Run{Kind: kind, Started: r.now()}
	defer func() {
		run.Seconds = r.now().Sub(run.Started).Seconds()
		r.mu.Lock()
		r.state.Runs = append(r.state.Runs, run)
		if len(r.state.Runs) > 50 {
			r.state.Runs = r.state.Runs[len(r.state.Runs)-50:]
		}
		r.saveState()
		r.mu.Unlock()
	}()
	// Budget guard: fresh usage numbers, then the run's estimated cost against Blackout's share and the key's remainder.
	u, err := r.Usage()
	r.mu.Lock()
	r.countCalls(1)
	if err == nil {
		r.usage = u
	}
	if kind == "full" {
		r.state.LastFullTry = run.Started
	} else {
		r.state.LastLightTry = run.Started
	}
	est := r.fullCost()
	if kind == "light" {
		est = r.lightCost()
	}
	budget := int(r.cfg.BudgetFraction * float64(r.usage.MonthlyCredit))
	month := r.state.MonthCalls
	r.mu.Unlock()
	switch {
	case err != nil && r.usage.MonthlyCredit == 0:
		run.Skipped = "CoinGecko /key unavailable: " + r.cfg.Redact(err.Error())
	case month+est > budget:
		run.Skipped = fmt.Sprintf("budget: Blackout used %d of %d this month; this run needs ~%d", month, budget, est)
	case r.usage.MonthlyRemaining > 0 && est > r.usage.MonthlyRemaining:
		run.Skipped = fmt.Sprintf("key has %d calls left this month; this run needs ~%d", r.usage.MonthlyRemaining, est)
	}
	if run.Skipped != "" {
		r.logf("%s refresh skipped: %s", kind, run.Skipped)
		return run
	}

	staging := filepath.Join(r.cfg.DataDir, "staging")
	os.RemoveAll(staging)
	ccfg := r.cfg.Collector
	ccfg.OutDir, ccfg.KeepLatest, ccfg.Prior, ccfg.Deepen, ccfg.MaxMints = staging, true, "", false, 0
	var res *collector.Result
	if kind == "full" {
		// A full run spends ~400 CoinGecko calls before its first RPC call: check the RPC first.
		if err = r.CheckRPC(ccfg); err != nil {
			err = fmt.Errorf("Solana RPC preflight: %w", err)
		} else {
			res, err = r.FullRun(ccfg)
		}
	} else {
		base := r.store.Current().LatestFull()
		if base == nil {
			err = errors.New("no full snapshot to refresh")
		} else {
			res, err = r.LightRun(ccfg, r.store.Path(base.ID), collector.LightOptions{MinUSD: r.cfg.LightMinUSD})
		}
	}
	defer os.RemoveAll(staging)
	if res != nil {
		run.CoinGecko, run.RPC = res.CoinGecko, res.RPC
	}
	r.mu.Lock()
	if res != nil {
		r.countCalls(res.CoinGecko)
	}
	monthNow := r.state.MonthCalls
	r.mu.Unlock()
	if errors.Is(err, collector.ErrUpToDate) {
		run.Skipped = err.Error()
		r.logf("light refresh skipped: %s", run.Skipped)
		return run
	}
	if err == nil && kind == "light" && res.Requested > 0 && float64(res.Failed) > r.cfg.FailureLimit*float64(res.Requested) {
		err = fmt.Errorf("%d of %d pools failed (limit %.0f%%); keeping the previous snapshot", res.Failed, res.Requested, 100*r.cfg.FailureLimit)
	}
	var e *store.Entry
	if err == nil {
		e, err = r.store.Publish(res.JSON)
	}
	if err != nil {
		run.Error = r.cfg.Redact(err.Error())
		r.logf("%s refresh failed (still serving %s): %s; calls used %d CoinGecko + %d RPC; Blackout month-to-date %d of %d",
			kind, r.store.Current().Latest.ID, run.Error, run.CoinGecko, run.RPC, monthNow, budget)
		return run
	}
	run.ID = e.ID
	r.mu.Lock()
	if kind == "full" {
		r.state.LastFull, r.state.LastFullCalls = run.Started, res.CoinGecko
	} else {
		r.state.LastLight = run.Started
	}
	r.mu.Unlock()
	r.logf("%s refresh published %s: %d CoinGecko + %d RPC calls; Blackout month-to-date %d of %d (%.1f%%); key total %d of %d",
		kind, e.ID, run.CoinGecko, run.RPC, monthNow, budget, 100*float64(monthNow)/float64(max(budget, 1)),
		r.usage.MonthlyUsed+run.CoinGecko, r.usage.MonthlyCredit)
	return run
}

// Loop checks every minute and runs whatever is due, replanning after each run.
func (r *Refresher) Loop(ctx context.Context) {
	if err := r.Replan(); err != nil {
		r.logf("plan: %v (retrying in 10 min)", err)
	}
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	lastPlan := r.now()
	for {
		if r.plan.FullEvery == 0 && r.now().Sub(lastPlan) >= 10*time.Minute {
			if err := r.Replan(); err != nil {
				r.logf("plan: %v", err)
			}
			lastPlan = r.now()
		}
		if kind := r.Due(); kind != "" {
			r.RunOnce(kind)
			if err := r.Replan(); err != nil {
				r.logf("plan: %v", err)
			}
			lastPlan = r.now()
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
