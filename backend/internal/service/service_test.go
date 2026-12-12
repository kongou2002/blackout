package service

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"blackout/backend/internal/collector"
	"blackout/backend/internal/store"
	"blackout/backend/internal/testutil"
)

const frozenFile = "../../../public/data/2026-12-12-19h-071cc0aa.json"
const frozenID = "2026-12-12-19h-071cc0aa"

func newStore(t *testing.T) (*store.Store, string) {
	t.Helper()
	dir := t.TempDir()
	s, err := store.Open(dir, 4, frozenFile)
	if err != nil {
		t.Fatal(err)
	}
	return s, dir
}

func doc(t *testing.T, shift int) []byte {
	raw, err := testutil.SelectSnapshot("../..")
	if err != nil {
		t.Fatal(err)
	}
	return testutil.Variant(raw, shift, "2026-12-13T05:00:00.000Z", nil)
}

func TestHTTP(t *testing.T) {
	s, _ := newStore(t)
	h := &Handler{Store: s, Prefix: "/blackout", Origins: map[string]bool{"https://blackout.channguyen.io.vn": true},
		Status: func() any { return map[string]string{"ok": "yes"} }, Now: time.Now}
	get := func(path string, hdr ...string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", path, nil)
		for i := 0; i+1 < len(hdr); i += 2 {
			req.Header.Set(hdr[i], hdr[i+1])
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}
	w := get("/blackout/latest.json", "Origin", "https://blackout.channguyen.io.vn")
	var latest struct{ ID, Kind, Frozen string }
	json.Unmarshal(w.Body.Bytes(), &latest)
	if w.Code != 200 || latest.ID != frozenID || latest.Kind != "frozen" || w.Header().Get("Access-Control-Allow-Origin") != "https://blackout.channguyen.io.vn" ||
		w.Header().Get("Cache-Control") != "public, max-age=60, stale-while-revalidate=300" {
		t.Fatalf("latest: %d %s %v", w.Code, w.Body, w.Header())
	}
	if w := get("/blackout/latest.json", "Origin", "https://evil.example"); w.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("CORS allowed for an unknown origin")
	}
	w = get("/blackout/snapshots/"+frozenID+".json", "Accept-Encoding", "gzip, br")
	if w.Code != 200 || w.Header().Get("Content-Encoding") != "gzip" || w.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" {
		t.Fatalf("snapshot: %d %v", w.Code, w.Header())
	}
	zr, _ := gzip.NewReader(w.Body)
	plain, _ := io.ReadAll(zr)
	want, _ := os.ReadFile(frozenFile)
	if !bytes.Equal(plain, want) {
		t.Fatal("gzip body differs from the snapshot")
	}
	if w := get("/blackout/snapshots/"+frozenID+".json", "If-None-Match", `"`+frozenID+`"`); w.Code != 304 {
		t.Fatalf("ETag: %d", w.Code)
	}
	if w := get("/blackout/snapshots/" + frozenID + ".json"); w.Header().Get("Content-Encoding") != "" || !bytes.Equal(w.Body.Bytes(), want) {
		t.Fatal("identity encoding")
	}
	for _, p := range []string{"/blackout/snapshots/../../etc/passwd.json", "/blackout/snapshots/2026-01-01-00h-00000000.json", "/other/latest.json", "/blackout/"} {
		if w := get(p); w.Code != 404 {
			t.Fatalf("%s: %d", p, w.Code)
		}
	}
	req := httptest.NewRequest("POST", "/blackout/latest.json", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 405 {
		t.Fatal("POST allowed")
	}
	req = httptest.NewRequest("OPTIONS", "/blackout/latest.json", nil)
	req.Header.Set("Origin", "https://blackout.channguyen.io.vn")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 204 || w.Header().Get("Access-Control-Allow-Methods") == "" {
		t.Fatal("preflight")
	}
	if w := get("/blackout/healthz"); w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("healthz")
	}
}

type fakes struct {
	usage    Usage
	usageErr error
	full     func() (*collector.Result, error)
	light    func() (*collector.Result, error)
	rpcErr   error
	fullRuns int
}

func refresher(t *testing.T, s *store.Store, dir string, f *fakes) *Refresher {
	clock := time.Date(2026, 12, 13, 6, 0, 0, 0, time.UTC)
	r := NewRefresher(Config{DataDir: dir, AutoFull: true, AutoLight: true}, s, t.Logf, func() time.Time { return clock })
	r.Usage = func() (Usage, error) { return f.usage, f.usageErr }
	r.FullRun = func(collector.Config) (*collector.Result, error) { f.fullRuns++; return f.full() }
	r.LightRun = func(collector.Config, string, collector.LightOptions) (*collector.Result, error) { return f.light() }
	r.CheckRPC = func(collector.Config) error { return f.rpcErr }
	return r
}

var plenty = Usage{Plan: "Test", MonthlyCredit: 500000, MonthlyUsed: 6000, MonthlyRemaining: 494000}

func TestFallbackKeepsServingOnFailure(t *testing.T) {
	s, dir := newStore(t)
	good := doc(t, 3)
	f := &fakes{usage: plenty,
		full: func() (*collector.Result, error) {
			return &collector.Result{CoinGecko: 420}, errors.New("rpc getGenesisHash HTTP 403")
		},
		light: func() (*collector.Result, error) {
			return &collector.Result{JSON: good, CoinGecko: 900, Requested: 900, Failed: 60}, nil
		}}
	r := refresher(t, s, dir, f)

	// Full run fails at the RPC: still serving the frozen snapshot, calls counted.
	if run := r.RunOnce("full"); run.Error == "" || s.Current().Latest.ID != frozenID || run.CoinGecko != 420 {
		t.Fatalf("full failure: %+v, latest %s", run, s.Current().Latest.ID)
	}
	// RPC preflight failure: the full collector is not even started.
	f.rpcErr = errors.New("403")
	if run := r.RunOnce("full"); run.Error == "" || f.fullRuns != 1 {
		t.Fatalf("preflight: %+v runs %d", run, f.fullRuns)
	}
	// Light run with 60/900 failed pools (> 5%): rejected, frozen still served.
	if run := r.RunOnce("light"); run.Error == "" || s.Current().Latest.ID != frozenID {
		t.Fatalf("light over failure limit: %+v", run)
	}
	// A good light run is published.
	f.light = func() (*collector.Result, error) {
		return &collector.Result{JSON: good, CoinGecko: 900, Requested: 900, Failed: 3}, nil
	}
	if run := r.RunOnce("light"); run.Error != "" || s.Current().Latest.ID != testutil.ID(good) {
		t.Fatalf("good light: %+v", run)
	}
	// A corrupt document from the collector is rejected; the previous latest stays.
	f.light = func() (*collector.Result, error) {
		return &collector.Result{JSON: []byte(`{"id":"x"}`), CoinGecko: 1}, nil
	}
	if run := r.RunOnce("light"); run.Error == "" || s.Current().Latest.ID != testutil.ID(good) {
		t.Fatalf("corrupt: %+v", run)
	}
	// Calls are counted: 5 /key calls + 420 (failed full) + 0 (preflight) + 900 (rejected light) + 900 + 1.
	if r.state.MonthCalls != 5+420+900+900+1 {
		t.Fatalf("month calls %d", r.state.MonthCalls)
	}
	// State survives a restart.
	r2 := refresher(t, s, dir, f)
	if r2.state.MonthCalls != r.state.MonthCalls || len(r2.state.Runs) != 5 {
		t.Fatalf("state not persisted: %+v", r2.state)
	}
}

func TestBudgetGuard(t *testing.T) {
	s, dir := newStore(t)
	f := &fakes{usage: Usage{MonthlyCredit: 10000, MonthlyUsed: 100, MonthlyRemaining: 9900},
		full: func() (*collector.Result, error) { t.Fatal("full run despite the budget"); return nil, nil }}
	r := refresher(t, s, dir, f)
	r.state.Month, r.state.MonthCalls = "2026-12", 2000 // budget 5000; a full run needs ~3600
	if run := r.RunOnce("full"); run.Skipped == "" {
		t.Fatal("not skipped")
	}
	f.usage = Usage{MonthlyCredit: 500000, MonthlyRemaining: 1000} // other users drained the key
	r.state.MonthCalls = 0
	if run := r.RunOnce("full"); run.Skipped == "" {
		t.Fatal("not skipped on key remainder")
	}
	f.usageErr, f.usage = errors.New("down"), Usage{}
	r.usage = Usage{}
	if run := r.RunOnce("full"); run.Skipped == "" {
		t.Fatal("not skipped without /key")
	}
}

func TestPlan(t *testing.T) {
	// The key in use: 500,000 calls/month, Blackout's share 50%; a full run ~3,600 calls, a light one ~1,050.
	p, ok := Choose(250000, 3600, 1050)
	if !ok || p.FullEvery != 24*time.Hour || p.LightEvery != 6*time.Hour || p.Monthly > 250000 {
		t.Fatalf("%v %v", p, ok)
	}
	if got := Project(24*time.Hour, 6*time.Hour, 3600, 1050); got != 30*3600+90*1050+30+90 {
		t.Fatalf("project %d", got)
	}
	if _, ok := Choose(1000, 3600, 1050); ok {
		t.Fatal("a 1,000-call monthly budget cannot fit any plan")
	}
	s, dir := newStore(t)
	r := refresher(t, s, dir, &fakes{usage: plenty})
	if err := r.Replan(); err != nil {
		t.Fatal(err)
	}
	// Base is the frozen snapshot: 1,016 pools at ≥ $100 → light cost 1016.
	if r.plan.FullEvery != 24*time.Hour || r.plan.LightEvery != 6*time.Hour || r.plan.Monthly > r.plan.Budget {
		t.Fatalf("plan %s", r.plan)
	}
	r.cfg.AutoFull, r.cfg.FullEvery = false, 12*time.Hour // fixed full interval: light adapts
	r.Replan()
	if r.plan.FullEvery != 12*time.Hour || r.plan.Monthly > r.plan.Budget {
		t.Fatalf("plan %s", r.plan)
	}
	if r.Due() != "full" {
		t.Fatal("a never-refreshed store should be due for a full run")
	}
}
