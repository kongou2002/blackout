// Command blackoutd is the live Blackout service for the VPS: it refreshes the dataset on a CoinGecko-budgeted
// schedule (full collector runs plus light candle-only refreshes) and serves the snapshots to the site.
//
//	GET /blackout/latest.json          latest snapshot id, kind, window, and the stored snapshots
//	GET /blackout/snapshots/<id>.json  one snapshot (gzip, immutable, CORS for the site origins)
//	GET /blackout/healthz              age of the latest snapshot, last runs, schedule, budget
//
//	blackoutd                 serve and refresh on schedule
//	blackoutd -once full      run one full refresh into the store and exit (likewise -once light)
//	blackoutd -plan           print the key's plan and the schedule that fits the budget, then exit
//
// Configuration is environment only (see deploy/blackout.env.example). Read-only on Solana: getGenesisHash and
// getMultipleAccounts. The CoinGecko key never leaves the server.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"blackout/backend/internal/collector"
	"blackout/backend/internal/service"
	"blackout/backend/internal/store"
)

func main() {
	once := flag.String("once", "", "run one refresh (full|light) into the store and exit")
	planOnly := flag.Bool("plan", false, "print the CoinGecko plan and the chosen schedule, then exit")
	envFile := flag.String("env", "", "optional KEY=VALUE file to load (does not override the environment)")
	flag.Parse()
	if *envFile != "" {
		loadDotEnv(*envFile)
	}
	redact := redactor(os.Getenv("SOLANA_RPC_URL"), os.Getenv("COINGECKO_PRO_API_KEY"))
	logger := log.New(redactWriter{os.Stdout, redact}, "", log.LstdFlags|log.LUTC)
	logf := logger.Printf

	dataDir := env("BLACKOUT_DATA_DIR", "/var/lib/blackout")
	st, err := store.Open(dataDir, envInt("BLACKOUT_KEEP", 28), os.Getenv("BLACKOUT_FROZEN_FILE"))
	if err != nil {
		logger.Fatal(err)
	}
	st.Log = logf
	idx := st.Current()
	logf("store %s: %d snapshots, latest %s (%s), frozen %v", dataDir, len(idx.Order), idx.Latest.ID, idx.Latest.Kind, idx.Frozen != nil)

	cfg := service.Config{
		DataDir: dataDir, Redact: redact, LightMinUSD: envFloat("BLACKOUT_LIGHT_MIN_USD", 100),
		BudgetFraction: envFloat("BLACKOUT_BUDGET_FRACTION", 0.5),
		Collector: collector.Config{
			APIKey: os.Getenv("COINGECKO_PRO_API_KEY"), RPCURL: os.Getenv("SOLANA_RPC_URL"),
			Workers: envInt("BLACKOUT_WORKERS", 5), Log: prefixWriter{logger},
			Client: &http.Client{Timeout: 60 * time.Second},
		},
	}
	cfg.FullEvery, cfg.AutoFull = cadence("BLACKOUT_FULL_EVERY", logger)
	cfg.LightEvery, cfg.AutoLight = cadence("BLACKOUT_LIGHT_EVERY", logger)
	cfg.LightOff = !cfg.AutoLight && cfg.LightEvery == 0
	refresh := env("BLACKOUT_REFRESH", "on") != "off"
	if (refresh || *once != "" || *planOnly) && cfg.Collector.APIKey == "" {
		logger.Fatal("COINGECKO_PRO_API_KEY is required to refresh (set BLACKOUT_REFRESH=off to only serve)")
	}
	r := service.NewRefresher(cfg, st, logf, time.Now)

	if *planOnly {
		if err := r.Replan(); err != nil {
			logger.Fatal(err)
		}
		return
	}
	if *once != "" {
		if *once != "full" && *once != "light" {
			logger.Fatal("-once must be full or light")
		}
		run := r.RunOnce(*once)
		if run.Error != "" || run.Skipped != "" {
			os.Exit(1)
		}
		return
	}

	origins := map[string]bool{}
	for _, o := range strings.Split(env("BLACKOUT_ORIGINS", "https://blackout.channguyen.io.vn,https://kongou2002.github.io"), ",") {
		if o = strings.TrimSpace(o); o != "" {
			origins[o] = true
		}
	}
	h := &service.Handler{Store: st, Prefix: env("BLACKOUT_PREFIX", "/blackout"), Origins: origins, Status: r.Status, Now: time.Now}
	addr := env("BLACKOUT_ADDR", "127.0.0.1:4180")
	srv := &http.Server{Addr: addr, Handler: h, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second,
		WriteTimeout: 60 * time.Second, IdleTimeout: 120 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if refresh {
		go r.Loop(ctx)
	} else {
		logf("BLACKOUT_REFRESH=off: serving only")
	}
	go func() {
		<-ctx.Done()
		shut, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		srv.Shutdown(shut)
	}()
	logf("listening on %s (prefix %s, CORS %v)", addr, h.Prefix, strings.Join(keys(origins), " "))
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		logger.Fatal(err)
	}
}

// cadence parses "auto" (default), "off"/"0", or a Go duration.
func cadence(name string, logger *log.Logger) (time.Duration, bool) {
	v := strings.TrimSpace(env(name, "auto"))
	switch v {
	case "auto", "":
		return 0, true
	case "off", "0":
		return 0, false
	}
	d, err := time.ParseDuration(v)
	if err != nil || d < 10*time.Minute {
		logger.Fatalf("%s=%q: use auto, off or a duration of at least 10m", name, v)
	}
	return d, false
}

// redactor hides the RPC URL (providers put keys in the path or query) and the CoinGecko key in logs and /healthz.
func redactor(rpcURL, key string) func(string) string {
	var pairs []string
	if rpcURL != "" {
		pairs = append(pairs, rpcURL, "$SOLANA_RPC_URL")
		if u, err := url.Parse(rpcURL); err == nil && u.Host != "" {
			if u.RawQuery != "" {
				pairs = append(pairs, u.RawQuery, "<query>")
			}
			if len(u.Path) > 1 {
				pairs = append(pairs, u.Path, "/<path>")
			}
		}
	}
	if len(key) >= 8 {
		pairs = append(pairs, key, "<key>")
	}
	r := strings.NewReplacer(pairs...)
	return r.Replace
}

type redactWriter struct {
	w      io.Writer
	redact func(string) string
}

func (r redactWriter) Write(b []byte) (int, error) {
	if _, err := io.WriteString(r.w, r.redact(string(b))); err != nil {
		return 0, err
	}
	return len(b), nil
}

func env(name, def string) string {
	if v, ok := os.LookupEnv(name); ok && v != "" {
		return v
	}
	return def
}

func envInt(name string, def int) int {
	if n, err := strconv.Atoi(env(name, "")); err == nil {
		return n
	}
	return def
}

func envFloat(name string, def float64) float64 {
	if f, err := strconv.ParseFloat(env(name, ""), 64); err == nil {
		return f
	}
	return def
}

func keys(m map[string]bool) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

type prefixWriter struct{ l *log.Logger }

func (p prefixWriter) Write(b []byte) (int, error) {
	for _, line := range strings.Split(strings.TrimRight(string(b), "\n"), "\n") {
		if !strings.HasPrefix(line, "  ohlcv") && !strings.HasPrefix(line, "  top pools") && !strings.HasPrefix(line, "  deep pages") {
			p.l.Print("collector: " + line)
		}
	}
	return len(b), nil
}

func loadDotEnv(path string) {
	f, err := os.Open(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, "env file:", err)
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(strings.TrimPrefix(k, "export "))
		if _, set := os.LookupEnv(k); !set {
			os.Setenv(k, strings.Trim(strings.TrimSpace(v), `"'`))
		}
	}
}
