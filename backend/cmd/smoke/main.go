// Command smoke validates the frozen dataset, recomputes the headline numbers, checks no secret ships, and (with
// --live) re-reads a sample of pool accounts on Solana mainnet with getAccountInfo (read-only).
//
//	smoke [-root DIR]          offline checks
//	smoke [-root DIR] --live   plus live on-chain owner re-verification
//
// The output format matches the original scripts/smoke.mjs line for line.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"blackout/backend/internal/model"
)

func main() {
	rootFlag := flag.String("root", "", "repository root (default: the directory holding public/data, searched upward)")
	live := flag.Bool("live", false, "re-read a sample of pool accounts on Solana mainnet")
	flag.Parse()
	root := *rootFlag
	if root == "" {
		root = findRoot()
	}
	os.Exit(run(os.Stdout, root, *live))
}

// run performs the checks, printing to w, and returns the exit code.
func run(w io.Writer, root string, live bool) int {
	failures := 0
	check := func(ok bool, label string) {
		if ok {
			fmt.Fprintln(w, "PASS "+label)
		} else {
			fmt.Fprintln(w, "FAIL "+label)
			failures++
		}
	}

	var latest struct{ ID string }
	if err := readJSON(filepath.Join(root, "public/data/latest.json"), &latest); err != nil {
		fmt.Fprintln(w, "smoke:", err)
		return 1
	}
	var data model.Snapshot
	if err := readJSON(filepath.Join(root, "public/data", latest.ID+".json"), &data); err != nil {
		fmt.Fprintln(w, "smoke:", err)
		return 1
	}
	fmt.Fprintln(w, "Snapshot", latest.ID, "· window", iso(data.Start), "→", iso(data.End))

	check(data.Schema == 2, "schema 2")
	check(data.Genesis == "5eykt4UsFv8P8NJdTREpY1vzqKqZKvdpKuc147dw2N9d", "snapshot was verified against Solana mainnet genesis")
	check(data.End-data.Start == 86400 && data.End%3600 == 0, "window is 24 completed UTC hours")
	programIDs := map[string]bool{}
	for _, p := range data.Programs {
		programIDs[p.ID] = true
	}
	var usable []model.Pool
	for _, p := range data.Pools {
		if p.Error == "" {
			usable = append(usable, p)
		}
	}
	every := func(f func(p model.Pool) bool) bool {
		for _, p := range usable {
			if !f(p) {
				return false
			}
		}
		return true
	}
	check(every(func(p model.Pool) bool { return programIDs[p.Owner] }), "every usable pool has a verified executable owner program")
	check(every(func(p model.Pool) bool {
		for _, c := range p.Candles {
			t := c[0]
			if t < float64(data.Start) || t >= float64(data.End) || math.Mod(t, 3600) != 0 {
				return false
			}
		}
		return true
	}), "all candles inside the completed window")
	check(every(func(p model.Pool) bool {
		seen := map[float64]bool{}
		for _, c := range p.Candles {
			seen[c[0]] = true
		}
		return len(p.Candles) <= 24 && len(seen) == len(p.Candles)
	}), "at most 24 unique hourly candles per pool")
	allTokens := true
	for _, c := range data.Cohorts {
		for _, m := range c.Mints {
			if _, ok := data.Tokens[m]; !ok {
				allTokens = false
			}
		}
	}
	check(allTokens, "every cohort mint has a token record")
	linked := 0
	for _, p := range usable {
		if len(p.Links) > 0 {
			linked++
		}
	}
	fmt.Fprintln(w, "  pools", len(data.Pools), "· usable", len(usable), "· with an on-chain mint link", linked, "· excluded", len(data.Pools)-len(usable))

	for _, floor := range model.Floors {
		for _, c := range data.Cohorts {
			lead := model.LeadProgram(&data, c.ID, floor)
			var off []string
			if lead != "" {
				off = []string{lead}
			}
			r := model.Analyze(&data, c.ID, floor, off)
			base := model.Analyze(&data, c.ID, floor, nil)
			check(base.Lost == 0 && r.Lost+r.Live == r.Baseline && r.Baseline+r.None == len(c.Mints),
				fmt.Sprintf("%s @ $%s accounting is consistent", c.ID, strconv.FormatFloat(floor, 'f', -1, 64)))
			name := "-"
			if lead != "" {
				name = model.ProgramName(&data, lead)
			}
			fmt.Fprintf(w, "  %s @ $%s: baseline %d/%d, single-program %d, switch off %s -> %d of %d go dark\n",
				c.Title, strconv.FormatFloat(floor, 'f', -1, 64), r.Baseline, len(c.Mints), base.Depth[0], name, r.Lost, r.Baseline)
		}
	}
	// A switched-off mint must have had every active pool on the switched-off program.
	{
		c := data.Cohorts[0]
		lead := model.LeadProgram(&data, c.ID, 1000)
		r := model.Analyze(&data, c.ID, 1000, []string{lead})
		ok := true
		for _, row := range r.Rows {
			if row.Status != "lost" {
				continue
			}
			for _, a := range row.Token.Pools {
				p := data.Pools[a]
				if !(p.Error != "" || p.Links[row.Token.Mint] == "" || model.Volume(&p) < 1000 || p.Owner == lead) {
					ok = false
				}
			}
		}
		check(ok, "every dark mint has no active pool outside the switched-off program")
	}

	// No secret in shipped files.
	secret := ""
	if env, err := os.ReadFile(filepath.Join(root, ".env")); err == nil {
		if m := regexp.MustCompile(`(?m)^COINGECKO_PRO_API_KEY=(.+)$`).FindSubmatch(env); m != nil {
			secret = strings.TrimSpace(string(m[1]))
		}
	}
	check(scan(filepath.Join(root, "public"), secret) && scan(filepath.Join(root, "dist"), secret), "no CoinGecko key or key header in public/ or dist/")

	if live {
		rpcURL := os.Getenv("SOLANA_RPC_URL")
		if rpcURL == "" {
			rpcURL = "https://api.mainnet-beta.solana.com"
		}
		var sample []string
		for _, c := range data.Cohorts {
			for _, m := range c.Mints[:min(3, len(c.Mints))] {
				pools := data.Tokens[m].Pools
				if len(pools) > 0 && data.Pools[pools[0]].Error == "" {
					sample = append(sample, pools[0])
				}
			}
		}
		same := 0
		for _, address := range sample {
			owner := liveOwner(rpcURL, address)
			expected := data.Pools[address].Owner
			status := "owner now " + owner
			if owner == expected {
				same++
				status = "owner unchanged"
			}
			fmt.Fprintln(w, "  live getAccountInfo", address, status, "("+model.ProgramName(&data, expected)+")")
			time.Sleep(300 * time.Millisecond)
		}
		check(same >= int(math.Ceil(float64(len(sample))*0.8)), fmt.Sprintf("live owner re-verification %d/%d", same, len(sample)))
	}
	if failures > 0 {
		fmt.Fprintln(w, failures, "check(s) failed")
		return 1
	}
	fmt.Fprintln(w, "All checks passed")
	return 0
}

// liveOwner reads the account owner at finalized commitment ("closed" if the account is gone). A rate-limited or
// failed read is retried a few times.
func liveOwner(rpcURL, address string) string {
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "getAccountInfo",
		"params": []any{address, map[string]any{"encoding": "base64", "dataSlice": map[string]int{"offset": 0, "length": 0}, "commitment": "finalized"}}})
	for attempt := 0; ; attempt++ {
		resp, err := http.Post(rpcURL, "application/json", bytes.NewReader(body))
		if err == nil {
			raw, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			var out struct {
				Result *struct {
					Value *struct{ Owner string } `json:"value"`
				} `json:"result"`
			}
			if resp.StatusCode == 200 && json.Unmarshal(raw, &out) == nil {
				if out.Result != nil && out.Result.Value != nil && out.Result.Value.Owner != "" {
					return out.Result.Value.Owner
				}
				return "closed"
			}
		}
		if attempt >= 4 {
			fmt.Fprintln(os.Stderr, "getAccountInfo failed for", address)
			return "unreachable"
		}
		time.Sleep(time.Second << attempt)
	}
}

func scan(dir, secret string) bool {
	if _, err := os.Stat(dir); err != nil {
		return true
	}
	ok := true
	header := regexp.MustCompile(`x-cg-pro-api-key`)
	filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return nil
		}
		text, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		if (secret != "" && bytes.Contains(text, []byte(secret))) || header.Match(text) {
			ok = false
		}
		return nil
	})
	return ok
}

func iso(sec int64) string { return time.Unix(sec, 0).UTC().Format("2006-01-02T15:04:05.000Z") }

func readJSON(path string, v any) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, v)
}

func findRoot() string {
	dir, _ := os.Getwd()
	for d := dir; ; d = filepath.Dir(d) {
		if _, err := os.Stat(filepath.Join(d, "public", "data", "latest.json")); err == nil {
			return d
		}
		if filepath.Dir(d) == d {
			return dir
		}
	}
}
