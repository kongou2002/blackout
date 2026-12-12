// Package collector rebuilds the frozen Blackout dataset (schema 2): three named Solana token cohorts from the
// CoinGecko Pro API, top-pool discovery, read-only Solana mainnet verification of every pool's owner program and
// mint link, and 24 completed hours of hourly pool volume.
//
// It is a port of the original scripts/refresh.mjs and writes byte-identical JSON for the same responses. Network
// requests run on five workers, but every result is applied in item order, so the output equals the JS collector's
// output with its work done in item order (the parity fixtures in backend/testdata were captured that way).
package collector

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gagliardetto/solana-go"

	"blackout/backend/internal/jsjson"
	"blackout/backend/internal/model"
)

const (
	hour       = 3600
	deepPages  = 3
	mainnet    = "5eykt4UsFv8P8NJdTREpY1vzqKqZKvdpKuc147dw2N9d"
	pumpFun    = "6EF8rrecthR5Dkzon8Nwu78hRvfCKubJ14M5uBEwF6P"
	defaultAPI = "https://pro-api.coingecko.com/api/v3"
	defaultRPC = "https://api.mainnet-beta.solana.com"
	discovery  = "CoinGecko top pools page 1 for every mint; pages 2–3 when the previous page was full (20 pools)."
)

var tokenPrograms = map[string]string{
	"TokenkegQfeZyiNwAJbNbGKPFXCWuBvf9Ss623VQ5DA": "SPL Token",
	"TokenzQdBNbLqP5VEhdkAS6EPFLC1PHnBqCXEpPxuEb": "Token-2022",
}

var excludedMints = map[string]bool{
	"So11111111111111111111111111111111111111112":  true, // wrapped SOL
	"EPjFWdd5AufqSSqeM2qN1xzybapC8G4wEGGkZwyTDt1v": true, // USDC
	"Es9vMFrzaCERmJfrF4H2FYD4KCoNkY11McCe8BenwNYB": true, // USDT
}

var mintPattern = regexp.MustCompile(`^[1-9A-HJ-NP-Za-km-z]{32,44}$`)

// Config controls one collector run.
type Config struct {
	APIKey     string       // CoinGecko Pro key (required; sent only as the x-cg-pro-api-key header)
	RPCURL     string       // Solana mainnet RPC (default api.mainnet-beta.solana.com; genesis hash is checked)
	APIBase    string       // CoinGecko API base (default pro-api.coingecko.com/api/v3)
	Client     *http.Client // default http.DefaultClient
	Now        func() time.Time
	Sleep      func(time.Duration)
	OutDir     string // where <id>.json and latest.json go
	Prior      string // reuse the cohorts of this snapshot (or, with Deepen, deepen it)
	Deepen     bool
	MaxMints   int  // keep only the first N mints of each cohort (bounded runs); 0 = all
	Workers    int  // concurrent CoinGecko requests (default 5)
	KeepLatest bool // do not repoint latest.json
	Log        io.Writer
}

// Result describes the written snapshot.
type Result struct {
	ID        string
	Path      string
	JSON      []byte // file contents
	Summary   string
	CoinGecko int // CoinGecko calls made by this run
	RPC       int // Solana RPC calls made by this run
	Failed    int // pools whose candles could not be read in this run
	Requested int // pools whose candles were requested in this run
}

type account struct {
	owner      any
	executable any
	data       []byte
	hasData    bool
	slot       any
}

type runner struct {
	cfg      Config
	client   *http.Client
	api      string
	rpcURL   string
	cgCalls  atomic.Int64
	rpcCalls atomic.Int64
	sleep    func(time.Duration)
	log      io.Writer
	logMu    sync.Mutex

	start, end float64
	tokens     *orderedMap // mint -> *jsjson.Object
	pools      *orderedMap // address -> *jsjson.Object
	labels     map[string]any
	programs   *orderedMap // owner -> *jsjson.Object
	fresh      []*jsjson.Object
}

func (r *runner) logf(format string, a ...any) {
	r.logMu.Lock()
	defer r.logMu.Unlock()
	fmt.Fprintf(r.log, format+"\n", a...)
}

// orderedMap is a JS Map with string keys.
type orderedMap struct {
	keys []string
	m    map[string]*jsjson.Object
}

func newOrderedMap() *orderedMap                          { return &orderedMap{m: map[string]*jsjson.Object{}} }
func (o *orderedMap) get(k string) (*jsjson.Object, bool) { v, ok := o.m[k]; return v, ok }
func (o *orderedMap) has(k string) bool                   { _, ok := o.m[k]; return ok }
func (o *orderedMap) set(k string, v *jsjson.Object) {
	if _, ok := o.m[k]; !ok {
		o.keys = append(o.keys, k)
	}
	o.m[k] = v
}
func (o *orderedMap) del(k string) {
	if _, ok := o.m[k]; !ok {
		return
	}
	delete(o.m, k)
	for i, key := range o.keys {
		if key == k {
			o.keys = append(o.keys[:i:i], o.keys[i+1:]...)
			return
		}
	}
}
func (o *orderedMap) values() []*jsjson.Object {
	out := make([]*jsjson.Object, len(o.keys))
	for i, k := range o.keys {
		out[i] = o.m[k]
	}
	return out
}
func (o *orderedMap) object() *jsjson.Object { // Object.fromEntries(map)
	obj := jsjson.NewObject()
	for _, k := range o.keys {
		obj.Set(k, o.m[k])
	}
	return obj
}

// mapKey turns a JS Map key (any JSON value) into a Go map key.
func mapKey(v any) string {
	if s, ok := v.(string); ok {
		return "s:" + s
	}
	return "v:" + string(jsjson.Stringify(v)) + fmt.Sprintf("%T", v)
}

func address(id any) (any, error) { // id?.replace(/^solana_/, '')
	if jsjson.IsNullish(id) {
		return jsjson.Undef, nil
	}
	s, ok := id.(string)
	if !ok {
		return nil, errors.New("TypeError: id.replace is not a function")
	}
	return strings.TrimPrefix(s, "solana_"), nil
}

func ref(pool any, side string) any { return jsjson.At(pool, "relationships", side, "data", "id") }

func testMint(v any) bool { s, ok := v.(string); return ok && mintPattern.MatchString(s) }

func numOr0(v any) float64 { // Number(v) || 0
	f := jsjson.ToNumber(v)
	if math.IsNaN(f) || f == 0 {
		return 0
	}
	return f
}

// prop is `obj.key` that throws on null/undefined obj; any other primitive yields undefined.
func prop(obj any, key string) (any, error) {
	if jsjson.IsNullish(obj) {
		return nil, fmt.Errorf("TypeError: cannot read properties of %v (reading '%s')", obj, key)
	}
	return jsjson.At(obj, key), nil
}

// iterate is `for (const x of v)` for JSON values (arrays; strings iterate code points).
func iterate(v any) ([]any, error) {
	switch x := v.(type) {
	case []any:
		return x, nil
	case string:
		out := []any{}
		for _, c := range x {
			out = append(out, string(c))
		}
		return out, nil
	}
	return nil, errors.New("TypeError: value is not iterable")
}

func arrayOf(v any) ([]any, error) { // Array.prototype methods on v
	if a, ok := v.([]any); ok {
		return a, nil
	}
	return nil, errors.New("TypeError: not an array")
}

func jsLength(v any) float64 {
	switch x := v.(type) {
	case []any:
		return float64(len(x))
	case string:
		return float64(len(utf16Units(x)))
	}
	return math.NaN()
}

func utf16Units(s string) []uint16 {
	var out []uint16
	for _, r := range s {
		if r >= 0x10000 {
			r -= 0x10000
			out = append(out, uint16(0xD800+(r>>10)), uint16(0xDC00+(r&0x3FF)))
		} else {
			out = append(out, uint16(r))
		}
	}
	return out
}

func or(v any, fallback any) any { // v || fallback
	if jsjson.Truthy(v) {
		return v
	}
	return fallback
}

func nullish(v any, fallback any) any { // v ?? fallback
	if jsjson.IsNullish(v) {
		return fallback
	}
	return v
}

// Run executes one collector run and writes the snapshot.
func Run(cfg Config) (*Result, error) {
	r, err := newRunner(cfg)
	if err != nil {
		return nil, err
	}
	now := r.cfg.Now().UTC().Truncate(time.Millisecond)
	r.setWindow(now)
	return r.run(now)
}

func newRunner(cfg Config) (*runner, error) {
	if cfg.APIKey == "" {
		return nil, errors.New("Set COINGECKO_PRO_API_KEY in .env")
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Workers <= 0 {
		cfg.Workers = 5
	}
	r := &runner{cfg: cfg, client: cfg.Client, api: cfg.APIBase, rpcURL: cfg.RPCURL, sleep: cfg.Sleep, log: cfg.Log,
		tokens: newOrderedMap(), pools: newOrderedMap(), labels: map[string]any{}, programs: newOrderedMap()}
	if r.client == nil {
		r.client = http.DefaultClient
	}
	if r.api == "" {
		r.api = defaultAPI
	}
	if r.rpcURL == "" {
		r.rpcURL = defaultRPC
	}
	if r.sleep == nil {
		r.sleep = time.Sleep
	}
	if r.log == nil {
		r.log = io.Discard
	}
	return r, nil
}

// setWindow picks 24 completed UTC hours; the newest hour must have closed at least 10 minutes before capture.
func (r *runner) setWindow(now time.Time) {
	nowSec := float64(now.UnixMilli()) / 1000
	r.end = math.Floor((nowSec-600)/hour) * hour
	r.start = r.end - 24*hour
}

func (r *runner) cg(path string) (any, error) {
	r.cgCalls.Add(1)
	label, _, _ := strings.Cut(path, "?")
	return r.request("GET", r.api+path, nil, map[string]string{"x-cg-pro-api-key": r.cfg.APIKey, "accept": "application/json"}, label)
}

func (r *runner) rpc(method string, params []any) (any, error) {
	r.rpcCalls.Add(1)
	body := jsjson.Stringify(jsjson.Obj("jsonrpc", "2.0", "id", 1.0, "method", method, "params", params))
	json, err := r.request("POST", r.rpcURL, body, map[string]string{"content-type": "application/json"}, "rpc "+method)
	if err != nil {
		return nil, err
	}
	if jsjson.IsNullish(json) {
		return nil, errors.New("TypeError: rpc response is " + string(jsjson.Stringify(json)))
	}
	if e := jsjson.At(json, "error"); jsjson.Truthy(e) || !jsjson.Truthy(jsjson.At(json, "result")) {
		code := "empty result"
		if jsjson.Truthy(e) {
			if c := jsjson.At(e, "code"); !jsjson.IsNullish(c) {
				code = string(jsjson.Stringify(c))
			} else {
				code = "undefined"
			}
		}
		return nil, fmt.Errorf("%s failed (%s)", method, code)
	}
	return jsjson.At(json, "result"), nil
}

// accounts reads finalized mainnet accounts, 100 keys per getMultipleAccounts call (read-only).
func (r *runner) accounts(keys []string, withData bool) (map[string]*account, []string, error) {
	result := map[string]*account{}
	order := []string{}
	for i := 0; i < len(keys); i += 100 {
		batch := keys[i:min(i+100, len(keys))]
		config := jsjson.Obj("commitment", "finalized", "encoding", "base64")
		if !withData {
			config.Set("dataSlice", jsjson.Obj("offset", 0.0, "length", 0.0))
		}
		batchAny := make([]any, len(batch))
		for j, k := range batch {
			batchAny[j] = k
		}
		read, err := r.rpc("getMultipleAccounts", []any{batchAny, config})
		if err != nil {
			return nil, nil, err
		}
		values, ok := jsjson.At(read, "value").([]any)
		if !ok {
			return nil, nil, errors.New("TypeError: getMultipleAccounts value is not an array")
		}
		if len(values) != len(batch) {
			return nil, nil, errors.New("Unexpected RPC account count")
		}
		for j, k := range batch {
			value := values[j]
			if _, seen := result[k]; !seen {
				order = append(order, k)
			}
			if !jsjson.Truthy(value) {
				result[k] = nil
				continue
			}
			a := &account{owner: jsjson.At(value, "owner"), executable: jsjson.At(value, "executable"), hasData: withData}
			if withData {
				enc, ok := jsjson.At(value, "data", 0).(string)
				if !ok {
					return nil, nil, errors.New("TypeError: account data is not base64")
				}
				a.data = nodeBase64(enc)
			}
			a.slot = jsjson.At(read, "context", "slot")
			result[k] = a
		}
		r.sleep(250 * time.Millisecond)
	}
	return result, order, nil
}

// nodeBase64 decodes like Buffer.from(s, 'base64'): non-alphabet characters are skipped, padding is optional,
// URL-safe characters are accepted, and decoding stops at the first '='.
func nodeBase64(s string) []byte {
	var clean strings.Builder
	for _, c := range s {
		switch {
		case c == '=':
			goto done
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '+', c == '/':
			clean.WriteRune(c)
		case c == '-':
			clean.WriteRune('+')
		case c == '_':
			clean.WriteRune('/')
		}
	}
done:
	t := clean.String()
	if len(t)%4 == 1 {
		t = t[:len(t)-1]
	}
	out, err := base64.RawStdEncoding.DecodeString(t)
	if err != nil {
		return nil
	}
	return out
}

// mapLimited runs fetch for every item on the configured workers, sleeping 650 ms after each item per worker,
// and returns the results in item order.
func mapLimited[T, R any](r *runner, items []T, label string, fetch func(T) R) []R {
	out := make([]R, len(items))
	var next, done atomic.Int64
	var wg sync.WaitGroup
	for w := 0; w < r.cfg.Workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				i := int(next.Add(1) - 1)
				if i >= len(items) {
					return
				}
				out[i] = fetch(items[i])
				if d := done.Add(1); d%50 == 0 {
					r.logf("  %s %d/%d", label, d, len(items))
				}
				r.sleep(650 * time.Millisecond)
			}
		}()
	}
	wg.Wait()
	return out
}

func (r *runner) addToken(mint string, name, symbol any) {
	if r.tokens.has(mint) {
		return
	}
	sym := or(symbol, nil)
	if sym == nil {
		u := utf16Units(mint)
		sym = string(utf16Decode(u[:min(6, len(u))]))
	}
	r.tokens.set(mint, jsjson.Obj("mint", mint, "name", or(name, mint), "symbol", sym))
}

func utf16Decode(u []uint16) []rune {
	var out []rune
	for i := 0; i < len(u); i++ {
		c := rune(u[i])
		if c >= 0xD800 && c <= 0xDBFF && i+1 < len(u) && u[i+1] >= 0xDC00 && u[i+1] <= 0xDFFF {
			out = append(out, 0x10000+(c-0xD800)<<10+(rune(u[i+1])-0xDC00))
			i++
			continue
		}
		out = append(out, c)
	}
	return out
}

func readSnapshot(path string) (*jsjson.Object, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	v, err := jsjson.Parse(raw)
	if err != nil {
		return nil, err
	}
	obj, ok := v.(*jsjson.Object)
	if !ok || jsjson.At(obj, "schema") != 2.0 {
		return nil, errors.New("Expected a schema 2 snapshot")
	}
	return obj, nil
}

func (r *runner) run(now time.Time) (*Result, error) {
	cfg := r.cfg
	var cohorts []any
	var prior *jsjson.Object
	var err error
	// ---------- 1. Cohorts ----------
	switch {
	case cfg.Deepen:
		// Keep cohorts, window, pools and candles of an earlier snapshot; only read deeper top-pool pages for
		// mints whose first page was full, then verify and collect the new pools in the same window.
		if prior, err = readSnapshot(cfg.Prior); err != nil {
			return nil, err
		}
		r.start = jsjson.ToNumber(prior.Get("start"))
		r.end = jsjson.ToNumber(prior.Get("end"))
		if cohorts, err = arrayOf(prior.Get("cohorts")); err != nil {
			return nil, err
		}
		for _, k := range prior.Get("tokens").(*jsjson.Object).Keys() {
			token := prior.Get("tokens").(*jsjson.Object).Get(k).(*jsjson.Object)
			mint, _ := token.Get("mint").(string)
			r.tokens.set(mint, token)
		}
		r.logf("Deepening %s", cfg.Prior)
	case cfg.Prior != "":
		if prior, err = readSnapshot(cfg.Prior); err != nil {
			return nil, err
		}
		priorCohorts, err := arrayOf(prior.Get("cohorts"))
		if err != nil {
			return nil, err
		}
		priorTokens, _ := prior.Get("tokens").(*jsjson.Object)
		for _, c := range priorCohorts {
			mints, err := iterate(jsjson.At(c, "mints"))
			if err != nil {
				return nil, err
			}
			for _, m := range mints {
				if !testMint(m) {
					return nil, errors.New("Invalid mint in frozen cohort")
				}
				t := priorTokens.Get(m.(string))
				if jsjson.IsNullish(t) {
					return nil, errors.New("TypeError: frozen cohort mint has no token record")
				}
				r.addToken(m.(string), jsjson.At(t, "name"), jsjson.At(t, "symbol"))
			}
		}
		for _, c := range priorCohorts {
			co := c.(*jsjson.Object).Clone()
			co.Set("frozenFrom", nullish(co.Get("frozenFrom"), prior.Get("id")))
			cohorts = append(cohorts, co)
		}
		r.logf("Reusing %d frozen cohorts from %s", len(cohorts), cfg.Prior)
	default:
		if cohorts, err = r.selectCohorts(); err != nil {
			return nil, err
		}
	}
	if !cfg.Deepen && cfg.MaxMints > 0 {
		keep := map[string]bool{}
		for _, c := range cohorts {
			co := c.(*jsjson.Object)
			mints, _ := co.Get("mints").([]any)
			mints = append([]any(nil), mints[:min(cfg.MaxMints, len(mints))]...)
			co.Set("mints", mints)
			inCohort := map[string]bool{}
			for _, m := range mints {
				s, _ := m.(string)
				inCohort[s] = true
				keep[s] = true
			}
			if src := co.Get("source"); jsjson.Truthy(src) {
				list, _ := src.([]any)
				filtered := []any{}
				for _, s := range list {
					if m, ok := jsjson.At(s, "mint").(string); ok && inCohort[m] {
						filtered = append(filtered, s)
					}
				}
				co.Set("source", filtered)
			}
		}
		for _, m := range append([]string(nil), r.tokens.keys...) {
			if !keep[m] {
				r.tokens.del(m)
			}
		}
	}
	for _, c := range cohorts {
		r.logf("Cohort %v %v mints", jsjson.At(c, "id"), jsjson.At(c, "mints", "length"))
	}
	if len(r.tokens.keys) == 0 {
		return nil, errors.New("Cohorts are empty")
	}

	// ---------- 2. Top-pool discovery ----------
	if cfg.Deepen {
		priorPools := prior.Get("pools").(*jsjson.Object)
		for _, k := range priorPools.Keys() {
			p := priorPools.Get(k).(*jsjson.Object)
			r.pools.set(k, p)
			r.labels[mapKey(p.Get("dex"))] = p.Get("dexName")
		}
		priorPrograms, _ := prior.Get("programs").([]any)
		for _, pv := range priorPrograms {
			p := pv.(*jsjson.Object)
			id, _ := p.Get("id").(string)
			labels := jsjson.NewObject()
			if l, ok := p.Get("labels").(*jsjson.Object); ok {
				labels = l.Clone()
			}
			r.programs.set(id, jsjson.Obj("id", p.Get("id"), "slot", p.Get("slot"), "labels", labels))
		}
	}
	if !cfg.Deepen {
		tokens := r.tokens.values()
		pages := mapLimited(r, tokens, "top pools", func(t *jsjson.Object) pageFetch { return r.fetchPages(t, 1, 1) })
		for i, token := range tokens {
			token.Set("pools", []any{})
			token.Set("excluded", []any{})
			if err := r.applyPages(token, pages[i]); err != nil {
				token.Set("error", "Top-pool discovery failed")
				r.logf("%v %s", token.Get("mint"), err)
			}
		}
	}
	// Deeper pages (2..3) only for mints whose previous page was full.
	var deep []*jsjson.Object
	for _, token := range r.tokens.values() {
		if jsjson.Truthy(token.Get("truncated")) && jsjson.ToNumber(nullish(token.Get("pagesRead"), 1.0)) < deepPages {
			deep = append(deep, token)
		}
	}
	r.logf("Reading deeper top-pool pages for %d mints with a full first page", len(deep))
	deepPagesRead := mapLimited(r, deep, "deep pages", func(t *jsjson.Object) pageFetch {
		first := int(jsjson.ToNumber(nullish(t.Get("pagesRead"), 1.0))) + 1
		return r.fetchPages(t, first, deepPages)
	})
	for i, token := range deep {
		if err := r.applyPages(token, deepPagesRead[i]); err != nil {
			token.Set("error", "Deeper top-pool discovery failed")
			r.logf("%v %s", token.Get("mint"), err)
		}
	}
	r.logf("Discovered %d new pools (%d total); verifying on Solana mainnet", len(r.fresh), len(r.pools.keys))
	if len(r.pools.keys) == 0 {
		return nil, errors.New("No pools discovered")
	}

	// ---------- 3. On-chain verification ----------
	genesis, err := r.rpc("getGenesisHash", []any{})
	if err != nil {
		return nil, err
	}
	if genesis != mainnet {
		return nil, errors.New("SOLANA_RPC_URL must point to Solana mainnet-beta")
	}
	freshAddrs := make([]string, len(r.fresh))
	for i, p := range r.fresh {
		freshAddrs[i] = p.Get("address").(string)
	}
	poolAccounts, poolOrder, err := r.accounts(freshAddrs, true)
	if err != nil {
		return nil, err
	}
	var owners []string
	seenOwner := map[string]bool{}
	for _, k := range poolOrder {
		a := poolAccounts[k]
		if a == nil || !jsjson.Truthy(a.owner) {
			continue
		}
		o, ok := a.owner.(string)
		if !ok {
			return nil, errors.New("unexpected non-string account owner")
		}
		if !seenOwner[o] {
			seenOwner[o] = true
			owners = append(owners, o)
		}
	}
	programAccounts, _, err := r.accounts(owners, false)
	if err != nil {
		return nil, err
	}
	if !cfg.Deepen {
		mintAccounts, _, err := r.accounts(append([]string(nil), r.tokens.keys...), false)
		if err != nil {
			return nil, err
		}
		for _, token := range r.tokens.values() {
			mint, _ := token.Get("mint").(string)
			var owner any = jsjson.Undef
			if a := mintAccounts[mint]; a != nil {
				owner = a.owner
			}
			name := "Missing"
			if s, ok := owner.(string); ok && tokenPrograms[s] != "" {
				name = tokenPrograms[s]
			} else if jsjson.Truthy(owner) {
				name = "Other owner"
			}
			token.Set("tokenProgram", name)
		}
	}
	pumpKey := solana.MustPublicKeyFromBase58(pumpFun)
	for _, pool := range r.fresh {
		addr := pool.Get("address").(string)
		acc := poolAccounts[addr]
		if acc != nil {
			pool.Set("slot", nullish(acc.slot, nil))
			pool.Set("owner", nullish(acc.owner, nil))
			pool.Set("dataLength", float64(len(acc.data)))
		} else {
			pool.Set("slot", nil)
			pool.Set("owner", nil)
			pool.Set("dataLength", 0.0)
		}
		if acc == nil {
			pool.Set("error", "Pool account not found at finalized commitment")
			continue
		}
		owner, _ := acc.owner.(string)
		if prog := programAccounts[owner]; jsjson.Truthy(acc.executable) || prog == nil || !jsjson.Truthy(prog.executable) {
			pool.Set("error", "Owner is not an executable program")
			continue
		}
		// Link each listed mint to the pool on chain: the mint's 32 bytes appear in the pool account data, or
		// (Pump.fun bonding curves, which do not store the mint) the pool address is the ["bonding-curve", mint] PDA.
		links := jsjson.NewObject()
		pool.Set("links", links)
		sides, _ := pool.Get("sides").([]any)
		for _, side := range sides {
			if !jsjson.Truthy(side) {
				continue
			}
			mint, ok := side.(string)
			if !ok {
				return nil, errors.New("Invalid public key input")
			}
			key, err := solana.PublicKeyFromBase58(mint)
			if err != nil {
				return nil, fmt.Errorf("Invalid public key input: %w", err)
			}
			if bytes.Contains(acc.data, key[:]) {
				links.Set(mint, "data")
			} else if owner == pumpFun {
				pda, _, err := solana.FindProgramAddress([][]byte{[]byte("bonding-curve"), key[:]}, pumpKey)
				if err == nil && pda.String() == addr {
					links.Set(mint, "pda")
				}
			}
		}
		if owner == pumpFun && len(acc.data) > 48 {
			pool.Set("curveComplete", acc.data[48] == 1)
		}
		program, ok := r.programs.get(owner)
		if !ok {
			program = jsjson.Obj("id", owner, "slot", programAccounts[owner].slot, "labels", jsjson.NewObject())
		}
		label := pool.Get("dex")
		if l, ok := r.labels[mapKey(pool.Get("dex"))]; ok && !jsjson.IsNullish(l) {
			label = l
		}
		label = nullish(label, "Unlabeled")
		labelKey, _ := jsjson.ToPrimitiveString(label).(string)
		counts := program.Get("labels").(*jsjson.Object)
		counts.Set(labelKey, jsjson.ToNumber(nullish(counts.Get(labelKey), 0.0))+1)
		r.programs.set(owner, program)
		pool.Set("dexName", label)
	}
	r.logf("Verified owners; %d executable owner programs in total; collecting completed hourly candles", len(r.programs.keys))

	// ---------- 4. Completed hourly OHLCV ----------
	// Page-1 pools are always fetched. Deeper-page pools are fetched only if CoinGecko reports any rolling 24h
	// volume; the rest are recorded as inactive without a candle request.
	var targets []*jsjson.Object
	for _, pool := range r.fresh {
		if !jsjson.Truthy(pool.Get("error")) && jsjson.ToNumber(pool.Get("page")) > 1 && !(jsjson.ToNumber(pool.Get("rolling24h")) > 0) {
			pool.Set("candles", []any{})
			pool.Set("skipped", "No rolling 24h volume reported on a deeper page")
		}
	}
	for _, pool := range r.fresh {
		if !jsjson.Truthy(pool.Get("error")) && !jsjson.Truthy(pool.Get("skipped")) {
			targets = append(targets, pool)
		}
	}
	candles := mapLimited(r, targets, "ohlcv", func(pool *jsjson.Object) candleResult { return r.fetchCandles(pool) })
	for i, pool := range targets {
		if candles[i].err != nil {
			pool.Delete("candles")
			pool.Set("error", "Hourly OHLCV unavailable")
			r.logf("%v %s", pool.Get("address"), candles[i].err)
			continue
		}
		pool.Set("candles", candles[i].rows)
	}

	// ---------- 5. Write snapshot ----------
	now = cfg.Now().UTC().Truncate(time.Millisecond)
	calls := jsjson.Obj("coingecko", float64(r.cgCalls.Load()), "rpc", float64(r.rpcCalls.Load()))
	if cfg.Deepen {
		calls.Set("coingecko", jsjson.ToNumber(calls.Get("coingecko"))+jsjson.ToNumber(jsjson.At(prior, "calls", "coingecko")))
		calls.Set("rpc", jsjson.ToNumber(calls.Get("rpc"))+jsjson.ToNumber(jsjson.At(prior, "calls", "rpc")))
	}
	snapshot := jsjson.NewObject()
	snapshot.Set("schema", 2.0)
	if cfg.Deepen {
		snapshot.Set("capturedAt", prior.Get("capturedAt"))
	} else {
		snapshot.Set("capturedAt", isoString(now))
	}
	snapshot.Set("start", r.start)
	snapshot.Set("end", r.end)
	snapshot.Set("genesis", genesis)
	snapshot.Set("calls", calls)
	if cfg.Deepen {
		snapshot.Set("deepenedAt", isoString(now))
		snapshot.Set("deepenedFrom", prior.Get("id"))
	}
	snapshot.Set("discovery", discovery)
	snapshot.Set("cohorts", cohorts)
	snapshot.Set("tokens", r.tokens.object())
	snapshot.Set("pools", r.pools.object())
	programs := []any{}
	for _, p := range r.programs.values() {
		out := p.Clone()
		id, _ := p.Get("id").(string)
		if name, ok := model.KnownPrograms[id]; ok {
			out.Set("name", name)
		} else {
			out.Set("name", topLabel(p.Get("labels").(*jsjson.Object)))
		}
		programs = append(programs, out)
	}
	snapshot.Set("programs", programs)
	id, path, out, err := writeSnapshot(cfg, snapshot, r.end)
	if err != nil {
		return nil, err
	}
	bad, still := 0, 0
	for _, p := range r.pools.values() {
		if jsjson.Truthy(p.Get("error")) {
			bad++
		}
	}
	for _, t := range r.tokens.values() {
		if jsjson.Truthy(t.Get("truncated")) {
			still++
		}
	}
	summary := fmt.Sprintf("%s · %d mints · %d pools · %d programs · %d excluded pools · %d mints still truncated · %s CoinGecko calls · %s RPC calls",
		id, len(r.tokens.keys), len(r.pools.keys), len(r.programs.keys), bad, still,
		jsjson.NumberString(jsjson.ToNumber(calls.Get("coingecko"))), jsjson.NumberString(jsjson.ToNumber(calls.Get("rpc"))))
	r.logf("%s", summary)
	return &Result{ID: id, Path: path, JSON: out, Summary: summary, CoinGecko: int(r.cgCalls.Load()), RPC: int(r.rpcCalls.Load()),
		Failed: failedCandles(candles), Requested: len(targets)}, nil
}

func failedCandles(c []candleResult) int {
	n := 0
	for _, x := range c {
		if x.err != nil {
			n++
		}
	}
	return n
}

// writeSnapshot names the snapshot <window end>h-<sha256 of its JSON without the id>, writes it to cfg.OutDir and,
// unless cfg.KeepLatest, repoints latest.json (via a rename, so readers never see a partial file).
func writeSnapshot(cfg Config, snapshot *jsjson.Object, end float64) (string, string, []byte, error) {
	body := jsjson.Stringify(snapshot)
	sum := sha256.Sum256(body)
	id := strings.Replace(isoString(time.UnixMilli(int64(end * 1000)).UTC())[:13], "T", "-", 1) + "h-" + hex.EncodeToString(sum[:])[:8]
	file := jsjson.NewObject()
	file.Set("id", id)
	for _, k := range snapshot.Keys() {
		file.Set(k, snapshot.Get(k))
	}
	out := append(jsjson.Stringify(file), '\n')
	if err := os.MkdirAll(cfg.OutDir, 0o755); err != nil {
		return "", "", nil, err
	}
	path := filepath.Join(cfg.OutDir, id+".json")
	if err := os.WriteFile(path, out, 0o644); err != nil {
		return "", "", nil, err
	}
	if !cfg.KeepLatest {
		tmp := filepath.Join(cfg.OutDir, ".latest.tmp")
		if err := os.WriteFile(tmp, append(jsjson.Stringify(jsjson.Obj("id", id)), '\n'), 0o644); err != nil {
			return "", "", nil, err
		}
		if err := os.Rename(tmp, filepath.Join(cfg.OutDir, "latest.json")); err != nil {
			return "", "", nil, err
		}
	}
	return id, path, out, nil
}

func isoString(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

// topLabel is the most common label, ties broken by localeCompare.
func topLabel(labels *jsjson.Object) any {
	keys := labels.Keys()
	if len(keys) == 0 {
		return jsjson.Undef
	}
	sort.SliceStable(keys, func(i, j int) bool {
		a, b := jsjson.ToNumber(labels.Get(keys[i])), jsjson.ToNumber(labels.Get(keys[j]))
		if d := b - a; d != 0 && !math.IsNaN(d) {
			return d < 0
		}
		return model.LocaleCompare(keys[i], keys[j]) < 0
	})
	return keys[0]
}

// ---------- cohort selection ----------

func (r *runner) selectCohorts() ([]any, error) {
	var cohorts []any
	// A. Fresh launches: Megafilter pools created 24-72h ago, three rolling-24h volume bands, up to 20 mints per band.
	{
		mints, source := []any{}, []any{}
		inCohort := map[string]bool{}
		for _, band := range [][2]float64{{100, 1000}, {1000, 10000}, {10000, 0}} {
			lo, hi := band[0], band[1]
			selected := 0
			for page := 1; page <= 4 && selected < 20; page++ {
				query := "networks=solana&pool_created_hour_min=24&pool_created_hour_max=72&sort=pool_created_at_desc&include=base_token" +
					"&page=" + fmt.Sprint(page) + "&h24_volume_usd_min=" + jsjson.NumberString(lo)
				if hi != 0 {
					query += "&h24_volume_usd_max=" + jsjson.NumberString(hi)
				}
				res, err := r.cg("/onchain/pools/megafilter?" + query)
				if err != nil {
					return nil, err
				}
				if jsjson.IsNullish(res) {
					return nil, errors.New("TypeError: empty megafilter response")
				}
				meta, err := metaMap(jsjson.At(res, "included"))
				if err != nil {
					return nil, err
				}
				data := jsjson.At(res, "data")
				list, err := iterate(data)
				if err != nil {
					return nil, err
				}
				for _, pool := range list {
					if jsjson.IsNullish(pool) {
						return nil, errors.New("TypeError: null pool")
					}
					id := ref(pool, "base_token")
					mint, err := address(id)
					if err != nil {
						return nil, err
					}
					attrs, err := prop(pool, "attributes")
					if err != nil {
						return nil, err
					}
					if jsjson.IsNullish(attrs) {
						return nil, errors.New("TypeError: pool.attributes is undefined")
					}
					volume24h := jsjson.ToNumber(jsjson.At(attrs, "volume_usd", "h24"))
					ms, _ := mint.(string)
					if !jsjson.Truthy(mint) || !testMint(mint) || excludedMints[ms] || inCohort[ms] || selected >= 20 {
						continue
					}
					if !jsjson.IsFinite(volume24h) || volume24h < lo || (hi != 0 && volume24h >= hi) {
						continue
					}
					mints = append(mints, ms)
					inCohort[ms] = true
					m := meta[mapKey(id)]
					r.addToken(ms, jsjson.At(m, "name"), jsjson.At(m, "symbol"))
					source = append(source, jsjson.Obj("mint", ms, "band", lo, "page", float64(page),
						"seedPool", jsjson.At(attrs, "address"), "poolCreatedAt", jsjson.At(attrs, "pool_created_at"), "volume24h", volume24h))
					selected++
				}
				if jsLength(data) < 20 {
					break
				}
			}
		}
		cohorts = append(cohorts, jsjson.Obj("id", "fresh", "title", "Fresh launches",
			"dek", "Solana tokens whose seed pool opened 24–72 hours before capture",
			"selection", "CoinGecko onchain Megafilter, network solana, pools created 24–72 hours before capture, newest first. Up to 20 distinct base mints in each rolling-24h pool volume band ($100–$999, $1,000–$9,999, $10,000+), scanning up to four pages per band. Wrapped SOL, USDC and USDT excluded.",
			"mints", mints, "source", source))
	}
	// B. Trending: base tokens of CoinGecko's trending Solana pools (24h), first 50 distinct mints.
	{
		mints, source := []any{}, []any{}
		inCohort := map[string]bool{}
		for page := 1; page <= 5 && len(mints) < 50; page++ {
			res, err := r.cg("/onchain/networks/solana/trending_pools?include=base_token&duration=24h&page=" + fmt.Sprint(page))
			if err != nil {
				return nil, err
			}
			if jsjson.IsNullish(res) {
				return nil, errors.New("TypeError: empty trending response")
			}
			meta, err := metaMap(jsjson.At(res, "included"))
			if err != nil {
				return nil, err
			}
			list, err := arrayOf(jsjson.At(res, "data"))
			if err != nil {
				return nil, err
			}
			for rank, pool := range list {
				if jsjson.IsNullish(pool) {
					return nil, errors.New("TypeError: null pool")
				}
				id := ref(pool, "base_token")
				mint, err := address(id)
				if err != nil {
					return nil, err
				}
				ms, _ := mint.(string)
				if !jsjson.Truthy(mint) || !testMint(mint) || excludedMints[ms] || inCohort[ms] || len(mints) >= 50 {
					continue
				}
				mints = append(mints, ms)
				inCohort[ms] = true
				m := meta[mapKey(id)]
				r.addToken(ms, jsjson.At(m, "name"), jsjson.At(m, "symbol"))
				attrs, err := prop(pool, "attributes")
				if err != nil {
					return nil, err
				}
				seed, err := prop(attrs, "address")
				if err != nil {
					return nil, err
				}
				source = append(source, jsjson.Obj("mint", ms, "page", float64(page), "rank", float64((page-1)*20+rank+1), "seedPool", seed))
			}
		}
		cohorts = append(cohorts, jsjson.Obj("id", "trending", "title", "Trending now",
			"dek", "Base tokens of CoinGecko’s trending Solana pools (24h)",
			"selection", "CoinGecko onchain trending pools for network solana, duration 24h, pages 1–5. The first 50 distinct base-token mints in rank order. Wrapped SOL, USDC and USDT excluded.",
			"mints", mints, "source", source))
	}
	// C. Listed long tail: CoinGecko "Solana Meme" category, market-cap ranks 101-200 within the category, mapped to Solana mints.
	{
		listRes, err := r.cg("/coins/list?include_platform=true")
		if err != nil {
			return nil, err
		}
		list, err := arrayOf(listRes)
		if err != nil {
			return nil, err
		}
		platform := map[string]any{}
		for _, coin := range list {
			if jsjson.IsNullish(coin) {
				return nil, errors.New("TypeError: null coin")
			}
			platform[mapKey(jsjson.At(coin, "id"))] = jsjson.At(coin, "platforms", "solana")
		}
		marketsRes, err := r.cg("/coins/markets?vs_currency=usd&category=solana-meme-coins&order=market_cap_desc&per_page=250&page=1")
		if err != nil {
			return nil, err
		}
		markets, err := arrayOf(marketsRes)
		if err != nil {
			return nil, err
		}
		mints, source := []any{}, []any{}
		inCohort := map[string]bool{}
		for index, coin := range markets {
			rank := index + 1
			if rank < 101 || rank > 200 {
				continue
			}
			if jsjson.IsNullish(coin) {
				return nil, errors.New("TypeError: null coin")
			}
			mint, ok := platform[mapKey(jsjson.At(coin, "id"))]
			if !ok {
				mint = jsjson.Undef
			}
			ms, _ := mint.(string)
			if !jsjson.Truthy(mint) || !testMint(mint) || excludedMints[ms] || inCohort[ms] {
				continue
			}
			mints = append(mints, ms)
			inCohort[ms] = true
			var symbol any = jsjson.Undef
			switch s := jsjson.At(coin, "symbol").(type) {
			case string:
				symbol = jsUpper(s)
			case nil, jsjson.Undefined:
			default:
				return nil, errors.New("TypeError: coin.symbol.toUpperCase is not a function")
			}
			r.addToken(ms, jsjson.At(coin, "name"), symbol)
			source = append(source, jsjson.Obj("mint", ms, "rank", float64(rank), "coinId", jsjson.At(coin, "id"), "marketCap", jsjson.At(coin, "market_cap")))
		}
		cohorts = append(cohorts, jsjson.Obj("id", "listed", "title", "Listed memes #101–200",
			"dek", "CoinGecko’s Solana Meme category, market-cap ranks 101–200",
			"selection", "CoinGecko /coins/markets for category solana-meme-coins ordered by market cap; positions 101–200 in that list, mapped to their Solana mint with /coins/list?include_platform=true. Coins without a Solana contract address are skipped.",
			"mints", mints, "source", source))
	}
	return cohorts, nil
}

// metaMap is new Map((included ?? []).map(entry => [entry.id, entry.attributes])).
func metaMap(included any) (map[string]any, error) {
	meta := map[string]any{}
	if jsjson.IsNullish(included) {
		return meta, nil
	}
	list, err := arrayOf(included)
	if err != nil {
		return nil, err
	}
	for _, entry := range list {
		if jsjson.IsNullish(entry) {
			return nil, errors.New("TypeError: null included entry")
		}
		meta[mapKey(jsjson.At(entry, "id"))] = jsjson.At(entry, "attributes")
	}
	return meta, nil
}

// ---------- top-pool discovery ----------

// pageFetch holds the parsed top-pool pages of one mint, fetched on a worker; applyPages then applies them in
// mint order exactly as the JS listPools() mutated its state.
type pageFetch struct {
	first int
	pages []parsedPage
	err   error // the request for the page after the last parsed one failed
}

type parsedPool struct {
	addr, attrs, dex any
	sides            []any
}

// parsedPage is what listPools() would do with one response. A JS TypeError part-way through leaves the labels
// and pools before it applied, so err is kept next to the partial lists.
type parsedPage struct {
	labels  [][2]any // [dex id, name]
	pools   []parsedPool
	dataLen float64
	err     error
}

func parsePage(res any) parsedPage {
	var pg parsedPage
	if jsjson.IsNullish(res) {
		pg.err = errors.New("TypeError: cannot destructure an empty response")
		return pg
	}
	if included := jsjson.At(res, "included"); !jsjson.IsNullish(included) {
		list, err := iterate(included)
		if err != nil {
			pg.err = err
			return pg
		}
		for _, dex := range list {
			t, err := prop(dex, "type")
			if err != nil {
				pg.err = err
				return pg
			}
			if t == "dex" {
				attrs, err := prop(dex, "attributes")
				if err != nil {
					pg.err = err
					return pg
				}
				name, err := prop(attrs, "name")
				if err != nil {
					pg.err = err
					return pg
				}
				pg.labels = append(pg.labels, [2]any{jsjson.At(dex, "id"), name})
			}
		}
	}
	data := jsjson.At(res, "data")
	list, err := iterate(data)
	if err != nil {
		pg.err = err
		return pg
	}
	for _, pool := range list {
		attrs, err := prop(pool, "attributes")
		if err != nil {
			pg.err = err
			return pg
		}
		addr, err := prop(attrs, "address")
		if err != nil {
			pg.err = err
			return pg
		}
		base, err := address(ref(pool, "base_token"))
		if err != nil {
			pg.err = err
			return pg
		}
		quote, err := address(ref(pool, "quote_token"))
		if err != nil {
			pg.err = err
			return pg
		}
		pg.pools = append(pg.pools, parsedPool{addr: addr, attrs: attrs, dex: ref(pool, "dex"), sides: []any{base, quote}})
	}
	pg.dataLen = jsLength(data)
	return pg
}

func (r *runner) fetchPages(token *jsjson.Object, first, last int) pageFetch {
	f := pageFetch{first: first}
	mint, _ := token.Get("mint").(string)
	for page := first; page <= last; page++ {
		res, err := r.cg("/onchain/networks/solana/tokens/" + mint + "/pools?include=dex&page=" + fmt.Sprint(page))
		if err != nil {
			f.err = err
			return f
		}
		pg := parsePage(res)
		f.pages = append(f.pages, pg)
		// The JS loop goes on only while listPools() succeeded and the page was full (token.truncated).
		if pg.err != nil || !(pg.dataLen >= 20) {
			return f
		}
	}
	return f
}

func (r *runner) applyPages(token *jsjson.Object, f pageFetch) error {
	for i, pg := range f.pages {
		if err := r.listPools(token, f.first+i, pg); err != nil {
			return err
		}
		if !jsjson.Truthy(token.Get("truncated")) {
			return nil
		}
	}
	return f.err
}

// listPools applies one parsed top-pool page to a token and the shared pool map, like the JS listPools().
func (r *runner) listPools(token *jsjson.Object, page int, pg parsedPage) error {
	for _, l := range pg.labels {
		r.labels[mapKey(l[0])] = l[1]
	}
	mint, _ := token.Get("mint").(string)
	var added []*jsjson.Object
	for _, pp := range pg.pools {
		base, quote := pp.sides[0], pp.sides[1]
		if !testMint(pp.addr) || !(base == mint || quote == mint) {
			excluded, ok := token.Get("excluded").([]any)
			if !ok {
				return errors.New("TypeError: token.excluded is not an array")
			}
			token.Set("excluded", append(excluded, jsjson.Obj("address", pp.addr, "reason", "Pool does not list this mint as base or quote")))
			continue
		}
		a := pp.addr.(string)
		poolsList, ok := token.Get("pools").([]any)
		if !ok {
			return errors.New("TypeError: token.pools is not an array")
		}
		found := false
		for _, p := range poolsList {
			if p == a {
				found = true
				break
			}
		}
		if !found {
			token.Set("pools", append(poolsList, a))
		}
		if !r.pools.has(a) {
			p := jsjson.Obj("address", a, "name", jsjson.At(pp.attrs, "name"), "dex", pp.dex, "sides", pp.sides,
				"page", float64(page), "reserveUsd", numOr0(jsjson.At(pp.attrs, "reserve_in_usd")),
				"createdAt", jsjson.At(pp.attrs, "pool_created_at"), "rolling24h", numOr0(jsjson.At(pp.attrs, "volume_usd", "h24")))
			r.pools.set(a, p)
			added = append(added, p)
		}
	}
	if pg.err != nil {
		return pg.err
	}
	token.Set("pagesRead", float64(page))
	token.Set("truncated", pg.dataLen >= 20)
	r.fresh = append(r.fresh, added...)
	return nil
}

// ---------- hourly OHLCV ----------

type candleResult struct {
	rows []any
	err  error
}

func (r *runner) fetchCandles(pool *jsjson.Object) candleResult {
	addr, _ := pool.Get("address").(string)
	path := "/onchain/networks/solana/pools/" + addr + "/ohlcv/hour?aggregate=1&limit=25&currency=usd&include_empty_intervals=true&before_timestamp=" + jsjson.NumberString(r.end)
	res, err := r.cg(path)
	if err != nil {
		return candleResult{err: err}
	}
	if jsjson.IsNullish(res) {
		return candleResult{err: errors.New("TypeError: empty OHLCV response")}
	}
	list, ok := jsjson.At(res, "data", "attributes", "ohlcv_list").([]any)
	if !ok {
		return candleResult{err: errors.New("Missing OHLCV list")}
	}
	type row struct{ t, v float64 }
	var rows []row
	for _, raw := range list {
		if jsjson.IsNullish(raw) {
			return candleResult{err: errors.New("TypeError: null candle")}
		}
		t, isNum := jsjson.At(raw, 0).(float64)
		if !isNum || !jsjson.IsFinite(t) || t != math.Trunc(t) || math.Mod(t, hour) != 0 || t < r.start || t >= r.end {
			continue
		}
		rows = append(rows, row{t, jsjson.ToNumber(jsjson.At(raw, 5))})
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].t < rows[j].t })
	seen := map[float64]bool{}
	out := make([]any, len(rows))
	for i, c := range rows {
		if !jsjson.IsFinite(c.v) || c.v < 0 || seen[c.t] {
			return candleResult{err: errors.New("Invalid or duplicate candle")}
		}
		seen[c.t] = true
		out[i] = []any{c.t, c.v}
	}
	return candleResult{rows: out}
}

// jsUpper is String.prototype.toUpperCase, including the unconditional special casings that expand.
func jsUpper(s string) string {
	var b strings.Builder
	for _, c := range s {
		if x, ok := specialUpper[c]; ok {
			b.WriteString(x)
			continue
		}
		b.WriteRune(toUpperRune(c))
	}
	return b.String()
}
