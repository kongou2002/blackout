package collector

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"blackout/backend/internal/jsjson"
	"blackout/backend/internal/testutil"
)

// candleServer answers every OHLCV request with 25 hourly candles of $7 ending before before_timestamp and
// fails RPC (a light refresh must not use it).
type candleServer struct{ ohlcv, other atomic.Int64 }

func (c *candleServer) RoundTrip(req *http.Request) (*http.Response, error) {
	if !strings.Contains(req.URL.Path, "/ohlcv/hour") {
		c.other.Add(1)
		return &http.Response{StatusCode: 500, Body: io.NopCloser(strings.NewReader("")), Header: http.Header{}}, nil
	}
	c.ohlcv.Add(1)
	before, _ := strconv.ParseInt(req.URL.Query().Get("before_timestamp"), 10, 64)
	var rows []string
	for i := int64(1); i <= 25; i++ {
		rows = append(rows, fmt.Sprintf("[%d,1,1,1,1,7]", before-i*3600))
	}
	body := `{"data":{"attributes":{"ohlcv_list":[` + strings.Join(rows, ",") + `]}}}`
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
}

func TestLightRefresh(t *testing.T) {
	raw, err := testutil.SelectSnapshot("../..")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	basePath := filepath.Join(dir, "base.json")
	os.WriteFile(basePath, raw, 0o644)
	baseV, _ := jsjson.Parse(raw)
	baseEnd := jsjson.ToNumber(jsjson.At(baseV, "end"))
	want, err := LightTargets(basePath, 100)
	if err != nil || want == 0 {
		t.Fatal(want, err)
	}
	srv := &candleServer{}
	now := time.Unix(int64(baseEnd), 0).Add(2*time.Hour + 15*time.Minute)
	cfg := Config{APIKey: "k", Client: &http.Client{Transport: srv}, Now: func() time.Time { return now },
		Sleep: func(time.Duration) {}, OutDir: filepath.Join(dir, "out"), KeepLatest: true}
	res, err := Light(cfg, basePath, LightOptions{MinUSD: 100})
	if err != nil {
		t.Fatal(err)
	}
	if res.CoinGecko != want || int(srv.ohlcv.Load()) != want || srv.other.Load() != 0 || res.RPC != 0 || res.Failed != 0 {
		t.Fatalf("calls %d (want %d), ohlcv %d, other %d", res.CoinGecko, want, srv.ohlcv.Load(), srv.other.Load())
	}
	v, _ := jsjson.Parse(res.JSON)
	start, end := jsjson.ToNumber(jsjson.At(v, "start")), jsjson.ToNumber(jsjson.At(v, "end"))
	if end != baseEnd+7200 || end-start != 86400 {
		t.Fatalf("window %v-%v, base end %v", start, end, baseEnd)
	}
	if jsjson.At(v, "refresh", "kind") != "light" || jsjson.At(v, "refresh", "base") != jsjson.At(baseV, "id") ||
		jsjson.ToNumber(jsjson.At(v, "refresh", "refreshedPools")) != float64(want) {
		t.Fatalf("refresh %s", jsjson.Stringify(jsjson.At(v, "refresh")))
	}
	// Refreshed pools: 24 candles of $7 inside the new window. Carried pools: only base candles inside it.
	pools := jsjson.At(v, "pools").(*jsjson.Object)
	refreshed, carried := 0, 0
	for _, k := range pools.Keys() {
		p := pools.Get(k)
		rows, _ := jsjson.At(p, "candles").([]any)
		for _, row := range rows {
			if t0 := jsjson.ToNumber(jsjson.At(row, 0)); t0 < start || t0 >= end {
				t.Fatalf("candle %v outside the window", t0)
			}
		}
		switch {
		case jsjson.At(p, "carried") == true:
			carried++
		case jsjson.Truthy(jsjson.At(p, "error")) || jsjson.Truthy(jsjson.At(p, "skipped")):
		default:
			refreshed++
			if len(rows) != 24 || jsjson.ToNumber(jsjson.At(rows[0], 1)) != 7 {
				t.Fatalf("refreshed pool %s has %d candles", k, len(rows))
			}
		}
	}
	if refreshed != want || carried == 0 {
		t.Fatalf("refreshed %d carried %d", refreshed, carried)
	}
	// Cohorts, tokens and programs are the base's.
	for _, k := range []string{"cohorts", "tokens", "programs", "genesis"} {
		if string(jsjson.Stringify(jsjson.At(v, k))) != string(jsjson.Stringify(jsjson.At(baseV, k))) {
			t.Fatalf("%s changed", k)
		}
	}
	// Same window as the base: nothing to do. A light snapshot is not a valid base.
	cfg.Now = func() time.Time { return time.Unix(int64(baseEnd), 0).Add(50 * time.Minute) }
	if _, err := Light(cfg, basePath, LightOptions{}); !errors.Is(err, ErrUpToDate) {
		t.Fatalf("want ErrUpToDate, got %v", err)
	}
	cfg.Now = func() time.Time { return now.Add(time.Hour) }
	if _, err := Light(cfg, res.Path, LightOptions{}); err == nil {
		t.Fatal("light refresh of a light snapshot accepted")
	}
}
