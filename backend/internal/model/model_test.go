package model

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

type golden struct {
	Snapshot string `json:"snapshot"`
	Results  []struct {
		Cohort     string  `json:"cohort"`
		Floor      float64 `json:"floor"`
		Mints      int     `json:"mints"`
		Baseline   int     `json:"baseline"`
		None       int     `json:"none"`
		Depth      [3]int  `json:"depth"`
		Incomplete int     `json:"incomplete"`
		Lead       string  `json:"lead"`
		LeadName   string  `json:"leadName"`
		SingleLost int     `json:"singleLost"`
		SingleLive int     `json:"singleLive"`
		Pair       *struct {
			IDs  [2]string `json:"ids"`
			Lost int       `json:"lost"`
		} `json:"pair"`
		Programs []struct {
			ID    string `json:"id"`
			Name  string `json:"name"`
			Mints int    `json:"mints"`
			Sole  int    `json:"sole"`
		} `json:"programs"`
		Rows []struct {
			Mint       string `json:"mint"`
			Status     string `json:"status"`
			Programs   int    `json:"programs"`
			Incomplete bool   `json:"incomplete"`
			Affected   bool   `json:"affected"`
		} `json:"rows"`
	} `json:"results"`
}

func load(t *testing.T) (*Snapshot, golden) {
	t.Helper()
	var g golden
	raw, err := os.ReadFile("../../testdata/headlines.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	raw, err = os.ReadFile("../../../public/data/" + g.Snapshot + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var s Snapshot
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatal(err)
	}
	return &s, g
}

// Every number the JS model (model.js + main.js bestPair) produced over the frozen snapshot, at all three floors.
func TestModelMatchesJSGolden(t *testing.T) {
	s, g := load(t)
	if len(g.Results) != 9 {
		t.Fatalf("golden has %d results", len(g.Results))
	}
	for _, want := range g.Results {
		base := Analyze(s, want.Cohort, want.Floor, nil)
		lead := LeadProgram(s, want.Cohort, want.Floor)
		single := base
		if lead != "" {
			single = Analyze(s, want.Cohort, want.Floor, []string{lead})
		}
		pair := BestPair(s, want.Cohort, want.Floor, base.Programs)
		name := ""
		if lead != "" {
			name = ProgramName(s, lead)
		}
		got := []any{len(base.Cohort.Mints), base.Baseline, base.None, base.Depth, base.Incomplete, lead, name, single.Lost, single.Live}
		exp := []any{want.Mints, want.Baseline, want.None, want.Depth, want.Incomplete, want.Lead, want.LeadName, want.SingleLost, want.SingleLive}
		if !reflect.DeepEqual(got, exp) {
			t.Errorf("%s @ %v: got %v want %v", want.Cohort, want.Floor, got, exp)
		}
		if (pair == nil) != (want.Pair == nil) || (pair != nil && (pair.IDs != want.Pair.IDs || pair.Lost != want.Pair.Lost)) {
			t.Errorf("%s @ %v: pair %+v want %+v", want.Cohort, want.Floor, pair, want.Pair)
		}
		if len(base.Programs) != len(want.Programs) {
			t.Fatalf("%s @ %v: %d programs want %d", want.Cohort, want.Floor, len(base.Programs), len(want.Programs))
		}
		for i, p := range base.Programs {
			w := want.Programs[i]
			if p.ID != w.ID || p.Name != w.Name || p.Mints != w.Mints || p.Sole != w.Sole {
				t.Errorf("%s @ %v: program %d = %s %s %d %d want %+v", want.Cohort, want.Floor, i, p.ID, p.Name, p.Mints, p.Sole, w)
			}
		}
		for i, r := range single.Rows {
			w := want.Rows[i]
			if r.Token.Mint != w.Mint || r.Status != w.Status || len(r.Groups) != w.Programs || r.Incomplete != w.Incomplete || r.Affected != w.Affected {
				t.Errorf("%s @ %v: row %d differs", want.Cohort, want.Floor, i)
			}
		}
	}
}

// The README headline figures, stated explicitly.
func TestReadmeHeadlines(t *testing.T) {
	s, _ := load(t)
	type tc struct {
		cohort       string
		floor        float64
		lead         string
		single, pair int
		baseline     int
	}
	for _, c := range []tc{
		{"fresh", 1000, "Pump.fun bonding curve", 17, 31, 40},
		{"trending", 1000, "PumpSwap AMM", 6, 14, 50},
		{"listed", 1000, "PumpSwap AMM", 21, 39, 64},
	} {
		base := Analyze(s, c.cohort, c.floor, nil)
		lead := LeadProgram(s, c.cohort, c.floor)
		single := Analyze(s, c.cohort, c.floor, []string{lead})
		pair := BestPair(s, c.cohort, c.floor, base.Programs)
		if ProgramName(s, lead) != c.lead || single.Lost != c.single || pair.Lost != c.pair || base.Baseline != c.baseline {
			t.Errorf("%s: %s %d/%d pair %d", c.cohort, ProgramName(s, lead), single.Lost, base.Baseline, pair.Lost)
		}
	}
	for _, c := range []tc{{"listed", 100, "Raydium AMM v4", 29, 0, 85}, {"listed", 10000, "PumpSwap AMM", 14, 0, 23}} {
		lead := LeadProgram(s, c.cohort, c.floor)
		r := Analyze(s, c.cohort, c.floor, []string{lead})
		if ProgramName(s, lead) != c.lead || r.Lost != c.single || r.Baseline != c.baseline {
			t.Errorf("%s @ %v: %s %d/%d", c.cohort, c.floor, ProgramName(s, lead), r.Lost, r.Baseline)
		}
	}
}
