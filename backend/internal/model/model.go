// Package model is the pure analysis over a frozen snapshot (schema 2): the activity rule, the switch and the
// depth counts. It is a line-for-line port of the original model.js and mirrors src/model.ts in the site.
package model

import (
	"sort"
	"sync"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

// Floors are the selectable activity floors (USD of 24h volume per pool); DefaultFloor is preselected.
var Floors = []float64{100, 1000, 10000}

const DefaultFloor = 1000

// KnownPrograms names public, well-known Solana program ids. Programs not listed here are named after the most
// common CoinGecko DEX label among their pools.
var KnownPrograms = map[string]string{
	"6EF8rrecthR5Dkzon8Nwu78hRvfCKubJ14M5uBEwF6P":  "Pump.fun bonding curve",
	"pAMMBay6oceH9fJKBRHGP5D4bD4sWpmSwMn52FMfXEA":  "PumpSwap AMM",
	"LanMV9sAd7wArD4vJFi2qDdfnVhFxYSUg6eADduJ3uj":  "Raydium LaunchLab",
	"675kPX9MHTjS2zt1qfr1NYHuzeLXfQM9H24wFSUt1Mp8": "Raydium AMM v4",
	"CPMMoo8L3F4NbTegBCKVNunggL7H1ZpdTHKxQB5qKP1C": "Raydium CPMM",
	"CAMMCzo5YL8w4VFF8KVHrK22GGUsp5VTaW7grrKgrWqK": "Raydium CLMM",
	"whirLbMiicVdio4qvUfM5KAg6Ct8VwpYzGff3uctyCc":  "Orca Whirlpools",
	"LBUZKhRxPF3XUpBCjp4YzTKgLccjZhTSDM9YuVaPwxo":  "Meteora DLMM",
	"Eo7WjKq67rjJQSZxS6z3YkapzY3eMj6Xy8X5EQVn5UaB": "Meteora DAMM v1",
	"cpamdpZCGKUy5JxQXB4dcpGPiikHawvSWAd6mEn1sGG":  "Meteora DAMM v2",
	"dbcij3LWUppWqq96dh6gJWwBifmcGfLSB5D4DuSMaqN":  "Meteora DBC",
}

// Snapshot is the dataset written by cmd/refresh (schema 2). src/types.ts mirrors these types.
type Snapshot struct {
	ID           string           `json:"id"`
	Schema       int              `json:"schema"`
	CapturedAt   string           `json:"capturedAt"`
	Start        int64            `json:"start"`
	End          int64            `json:"end"`
	Genesis      string           `json:"genesis"`
	Calls        Calls            `json:"calls"`
	DeepenedAt   string           `json:"deepenedAt,omitempty"`
	DeepenedFrom string           `json:"deepenedFrom,omitempty"`
	Refresh      *LightRefresh    `json:"refresh,omitempty"`
	Discovery    string           `json:"discovery"`
	Cohorts      []Cohort         `json:"cohorts"`
	Tokens       map[string]Token `json:"tokens"`
	Pools        map[string]Pool  `json:"pools"`
	Programs     []Program        `json:"programs"`
}

// LightRefresh marks a blackoutd light refresh: candles re-read for the base snapshot's active pools.
type LightRefresh struct {
	Kind           string  `json:"kind"`
	Base           string  `json:"base"`
	BaseCapturedAt string  `json:"baseCapturedAt"`
	MinUSD         float64 `json:"minUsd"`
	RefreshedPools int     `json:"refreshedPools"`
	CarriedPools   int     `json:"carriedPools"`
}

type Calls struct {
	CoinGecko int `json:"coingecko"`
	RPC       int `json:"rpc"`
}

type Cohort struct {
	ID         string         `json:"id"`
	Title      string         `json:"title"`
	Dek        string         `json:"dek"`
	Selection  string         `json:"selection"`
	Mints      []string       `json:"mints"`
	Source     []CohortSource `json:"source,omitempty"`
	FrozenFrom string         `json:"frozenFrom,omitempty"`
}

// CohortSource records why a mint is in its cohort. Fresh: band, page, seedPool, poolCreatedAt, volume24h.
// Trending: page, rank, seedPool. Listed: rank, coinId, marketCap.
type CohortSource struct {
	Mint          string   `json:"mint"`
	Band          float64  `json:"band,omitempty"`
	Page          int      `json:"page,omitempty"`
	Rank          int      `json:"rank,omitempty"`
	SeedPool      string   `json:"seedPool,omitempty"`
	PoolCreatedAt string   `json:"poolCreatedAt,omitempty"`
	Volume24h     float64  `json:"volume24h,omitempty"`
	CoinID        string   `json:"coinId,omitempty"`
	MarketCap     *float64 `json:"marketCap,omitempty"`
}

type Token struct {
	Mint         string     `json:"mint"`
	Name         string     `json:"name"`
	Symbol       string     `json:"symbol"`
	Pools        []string   `json:"pools,omitempty"`
	Excluded     []Excluded `json:"excluded,omitempty"`
	PagesRead    int        `json:"pagesRead,omitempty"`
	Truncated    bool       `json:"truncated,omitempty"`
	Error        string     `json:"error,omitempty"`
	TokenProgram string     `json:"tokenProgram,omitempty"`
}

type Excluded struct {
	Address string `json:"address,omitempty"`
	Reason  string `json:"reason"`
}

// Candle is [unix hour start, USD volume].
type Candle [2]float64

type Pool struct {
	Address       string            `json:"address"`
	Name          string            `json:"name"`
	Dex           string            `json:"dex"`
	Sides         []*string         `json:"sides"`
	Page          int               `json:"page"`
	ReserveUsd    float64           `json:"reserveUsd"`
	CreatedAt     *string           `json:"createdAt"`
	Rolling24h    float64           `json:"rolling24h"`
	Slot          *int64            `json:"slot"`
	Owner         string            `json:"owner"`
	DataLength    int               `json:"dataLength"`
	Links         map[string]string `json:"links,omitempty"`
	CurveComplete *bool             `json:"curveComplete,omitempty"`
	DexName       string            `json:"dexName,omitempty"`
	Candles       []Candle          `json:"candles,omitempty"`
	Carried       bool              `json:"carried,omitempty"`
	Skipped       string            `json:"skipped,omitempty"`
	Error         string            `json:"error,omitempty"`
}

type Program struct {
	ID     string         `json:"id"`
	Slot   int64          `json:"slot"`
	Labels map[string]int `json:"labels"`
	Name   string         `json:"name"`
}

// Volume is the sum of hourly USD volume over the completed 24-hour window.
func Volume(p *Pool) float64 {
	sum := 0.0
	for _, c := range p.Candles {
		sum += c[1]
	}
	return sum
}

// TradedHours counts hours with non-zero volume.
func TradedHours(p *Pool) int {
	n := 0
	for _, c := range p.Candles {
		if c[1] > 0 {
			n++
		}
	}
	return n
}

// Exclusion says why a sampled pool does not count as a venue for this mint ("" = it can count, subject to the floor).
func Exclusion(p *Pool, mint string) string {
	if p.Error != "" {
		return p.Error
	}
	if p.Links[mint] == "" {
		return "Mint not linked to pool account on chain"
	}
	return ""
}

// CohortOf returns the cohort with this id, or the first cohort.
func CohortOf(s *Snapshot, id string) *Cohort {
	for i := range s.Cohorts {
		if s.Cohorts[i].ID == id {
			return &s.Cohorts[i]
		}
	}
	return &s.Cohorts[0]
}

type ActivePool struct {
	*Pool
	USD float64
}

type Row struct {
	Token      *Token
	Groups     map[string][]ActivePool
	Order      []string // owner programs in first-seen order (JS Map order)
	Excluded   []Excluded
	Status     string // none | lost | live
	Incomplete bool
	Affected   bool
}

type ProgramStat struct {
	Program
	Mints int
	Sole  int
}

type Result struct {
	Cohort     *Cohort
	Rows       []Row
	Baseline   int
	Programs   []ProgramStat
	Lost       int
	Live       int
	None       int
	Depth      [3]int
	Incomplete int
}

var (
	collatorOnce sync.Once
	collator     *collate.Collator
	collatorMu   sync.Mutex
)

// LocaleCompare approximates String.prototype.localeCompare with the default (root) collation.
func LocaleCompare(a, b string) int {
	collatorOnce.Do(func() { collator = collate.New(language.Und) })
	collatorMu.Lock()
	defer collatorMu.Unlock()
	return collator.CompareString(a, b)
}

// Analyze applies the activity rule and the switch. A pool is an active venue for a mint when its owner program
// is a verified executable, the mint is linked to the pool on chain, and its summed hourly USD volume over the 24
// completed hours is at least floor.
func Analyze(s *Snapshot, cohortID string, floor float64, off []string) Result {
	cohort := CohortOf(s, cohortID)
	offSet := map[string]bool{}
	for _, id := range off {
		offSet[id] = true
	}
	stats := map[string]*ProgramStat{}
	order := []string{}
	for _, p := range s.Programs {
		if _, ok := stats[p.ID]; !ok {
			order = append(order, p.ID)
		}
		ps := &ProgramStat{Program: p}
		ps.Name = ProgramName(s, p.ID)
		stats[p.ID] = ps
	}
	res := Result{Cohort: cohort}
	for _, mint := range cohort.Mints {
		token := s.Tokens[mint]
		tok := token
		row := Row{Token: &tok, Groups: map[string][]ActivePool{}}
		row.Excluded = append(row.Excluded, token.Excluded...)
		for _, address := range token.Pools {
			pool := s.Pools[address]
			if reason := Exclusion(&pool, mint); reason != "" {
				row.Excluded = append(row.Excluded, Excluded{Address: address, Reason: reason})
				continue
			}
			usd := Volume(&pool)
			if usd < floor {
				continue
			}
			if _, ok := row.Groups[pool.Owner]; !ok {
				row.Order = append(row.Order, pool.Owner)
			}
			p := pool
			row.Groups[pool.Owner] = append(row.Groups[pool.Owner], ActivePool{Pool: &p, USD: usd})
		}
		remaining := 0
		for _, owner := range row.Order {
			st := stats[owner]
			st.Mints++
			if len(row.Groups) == 1 {
				st.Sole++
			}
			if !offSet[owner] {
				remaining++
			}
			if offSet[owner] {
				row.Affected = true
			}
		}
		switch {
		case len(row.Groups) == 0:
			row.Status = "none"
		case remaining == 0:
			row.Status = "lost"
		default:
			row.Status = "live"
		}
		row.Incomplete = token.Error != "" || token.Truncated || len(row.Excluded) > 0
		res.Rows = append(res.Rows, row)
	}
	for _, r := range res.Rows {
		switch r.Status {
		case "lost":
			res.Lost++
		case "live":
			res.Live++
		case "none":
			res.None++
		}
		n := len(r.Groups)
		switch {
		case n == 1:
			res.Depth[0]++
		case n == 2:
			res.Depth[1]++
		case n >= 3:
			res.Depth[2]++
		}
		if r.Incomplete {
			res.Incomplete++
		}
	}
	res.Baseline = len(res.Rows) - res.None
	for _, id := range order {
		st := stats[id]
		if st.Mints > 0 || offSet[id] {
			res.Programs = append(res.Programs, *st)
		}
	}
	sort.SliceStable(res.Programs, func(i, j int) bool {
		a, b := res.Programs[i], res.Programs[j]
		if a.Mints != b.Mints {
			return a.Mints > b.Mints
		}
		if c := LocaleCompare(a.Name, b.Name); c != 0 {
			return c < 0
		}
		return LocaleCompare(a.ID, b.ID) < 0
	})
	return res
}

// LeadProgram is the single program whose removal darkens the most mints in this cohort at this floor.
func LeadProgram(s *Snapshot, cohortID string, floor float64) string {
	programs := Analyze(s, cohortID, floor, nil).Programs
	sort.SliceStable(programs, func(i, j int) bool {
		a, b := programs[i], programs[j]
		if a.Sole != b.Sole {
			return a.Sole > b.Sole
		}
		return a.Mints > b.Mints
	})
	if len(programs) == 0 {
		return ""
	}
	return programs[0].ID
}

// Pair is the best two-program switch.
type Pair struct {
	IDs  [2]string
	Lost int
}

// BestPair searches pairs among the first eight programs (by mints) for the one that darkens the most mints.
func BestPair(s *Snapshot, cohortID string, floor float64, programs []ProgramStat) *Pair {
	var best *Pair
	top := programs
	if len(top) > 8 {
		top = top[:8]
	}
	for i := 0; i < len(top); i++ {
		for j := i + 1; j < len(top); j++ {
			r := Analyze(s, cohortID, floor, []string{top[i].ID, top[j].ID})
			if best == nil || r.Lost > best.Lost {
				best = &Pair{IDs: [2]string{top[i].ID, top[j].ID}, Lost: r.Lost}
			}
		}
	}
	return best
}

// ProgramName is the well-known name, else the stored name, else the id.
func ProgramName(s *Snapshot, id string) string {
	if name, ok := KnownPrograms[id]; ok {
		return name
	}
	for _, p := range s.Programs {
		if p.ID == id {
			if p.Name != "" {
				return p.Name
			}
			break
		}
	}
	return id
}
