// Command refresh rebuilds the frozen Blackout dataset.
//
//	refresh                              select fresh cohorts and collect everything
//	refresh public/data/X.json           keep the cohorts (same mints) of an earlier snapshot, re-collect the rest
//	refresh --deepen public/data/X.json  keep everything, read deeper top-pool pages for mints whose first page
//	                                     was full, verify and collect only the new pools
//
// Flags: -out DIR (default <repo>/public/data), -keep-latest (do not repoint latest.json), -max-mints N (first N
// mints per cohort, for bounded runs), -replay FILE (serve HTTP from a recording, freeze the clock, no sleeps).
// Server-side only: the CoinGecko Pro key is read from the environment or the repo's .env (gitignored) and is never
// written to the dataset or shipped to the site. Solana access is read-only (getGenesisHash, getMultipleAccounts).
package main

import (
	"bufio"
	"flag"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"blackout/backend/internal/collector"
)

func main() {
	deepen := flag.Bool("deepen", false, "deepen the given snapshot: read top-pool pages 2–3 for mints whose first page was full")
	out := flag.String("out", "", "output directory (default <repo>/public/data)")
	keepLatest := flag.Bool("keep-latest", false, "write the new snapshot without repointing latest.json")
	maxMints := flag.Int("max-mints", 0, "keep only the first N mints of each cohort (0 = all)")
	replay := flag.String("replay", "", "serve all HTTP from this recording (parity runs; no network)")
	workers := flag.Int("workers", 5, "concurrent CoinGecko requests")
	flag.Parse()

	root := repoRoot()
	loadDotEnv(filepath.Join(root, ".env"))
	cfg := collector.Config{
		APIKey: os.Getenv("COINGECKO_PRO_API_KEY"), RPCURL: os.Getenv("SOLANA_RPC_URL"),
		OutDir: *out, Deepen: *deepen, MaxMints: *maxMints, KeepLatest: *keepLatest, Workers: *workers, Log: os.Stdout,
	}
	if cfg.OutDir == "" {
		cfg.OutDir = filepath.Join(root, "public", "data")
	}
	if flag.NArg() > 0 {
		cfg.Prior = flag.Arg(0)
	} else if *deepen {
		fail(fmt.Errorf("--deepen needs a snapshot path"))
	}
	if *replay != "" {
		rec, err := collector.LoadRecording(*replay)
		if err != nil {
			fail(err)
		}
		cfg.Client = &http.Client{Transport: collector.NewReplayTransport(rec)}
		frozen := time.UnixMilli(rec.Now)
		cfg.Now = func() time.Time { return frozen }
		cfg.Sleep = func(time.Duration) {}
		if cfg.APIKey == "" {
			cfg.APIKey = "replay-key-not-used"
		}
		cfg.RPCURL = "https://api.mainnet-beta.solana.com" // the recordings were made against the public endpoint
	}
	if _, err := collector.Run(cfg); err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "refresh:", err)
	os.Exit(1)
}

// repoRoot is the directory holding public/data: the working directory or one of its parents.
func repoRoot() string {
	dir, _ := os.Getwd()
	for d := dir; ; d = filepath.Dir(d) {
		if st, err := os.Stat(filepath.Join(d, "public", "data")); err == nil && st.IsDir() {
			return d
		}
		if filepath.Dir(d) == d {
			return dir
		}
	}
}

// loadDotEnv sets KEY=VALUE lines from a .env file without overriding the environment.
func loadDotEnv(path string) {
	f, err := os.Open(path)
	if err != nil {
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
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		if _, set := os.LookupEnv(k); !set {
			os.Setenv(k, v)
		}
	}
}
