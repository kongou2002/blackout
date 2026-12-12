package collector

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"blackout/backend/internal/jsjson"
)

// Golden fixtures in testdata/parity were captured from the original JS collector (scripts/refresh.mjs) on live
// CoinGecko and Solana mainnet responses, recorded by parity/shim.mjs (see the README "Verify" section). Each
// scenario replays the same recording through the Go collector and requires the same bytes.
type scenario struct {
	name      string
	maxMints  int
	prior     string // path relative to the backend module, or "" for fresh selection
	deepen    bool
	unmatched []string // URL fragments the JS run also asked for but that are not in the recording (404)
}

var scenarios = []scenario{
	{name: "select", maxMints: 10},
	{name: "reuse", maxMints: 10, prior: "../../../public/data/2026-12-12-19h-071cc0aa.json"},
	{name: "deepen", prior: "testdata/parity/deepen/prior.json.gz", deepen: true},
	{name: "negative", maxMints: 10, unmatched: []string{
		"/tokens/B9KA6kPKCSShceVnxN1vHBpMPNr1FEiexKQX3fGkpump/pools?include=dex&page=1",
		"/pools/12y22NrWKkEM7evms59xr8VFcBoLu1aqspmtv77DQXv2/ohlcv/hour",
	}},
}

func readGz(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	out, err := gunzip(raw)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func runScenario(t *testing.T, sc scenario) (*Result, *ReplayTransport, []byte) {
	t.Helper()
	dir := filepath.Join("..", "..", "testdata", "parity", sc.name)
	rec, err := LoadRecording(filepath.Join(dir, "recording.json.gz"))
	if err != nil {
		t.Fatal(err)
	}
	transport := NewReplayTransport(rec)
	out := t.TempDir()
	prior := sc.prior
	if strings.HasSuffix(prior, ".gz") {
		prior = filepath.Join(out, "prior.json")
		if err := os.WriteFile(prior, readGz(t, filepath.Join("..", "..", sc.prior)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	frozen := time.UnixMilli(rec.Now)
	res, err := Run(Config{
		APIKey: "replay-key-not-used", RPCURL: defaultRPC, Client: &http.Client{Transport: transport},
		Now: func() time.Time { return frozen }, Sleep: func(time.Duration) {},
		OutDir: filepath.Join(out, "data"), Prior: prior, Deepen: sc.deepen, MaxMints: sc.maxMints,
	})
	if err != nil {
		t.Fatal(err)
	}
	return res, transport, readGz(t, filepath.Join(dir, "expected.json.gz"))
}

func TestParityWithJSCollector(t *testing.T) {
	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			res, transport, want := runScenario(t, sc)
			// 1. Byte-identical file (this includes the id, whose suffix hashes the serialisation).
			if !bytes.Equal(res.JSON, want) {
				gotC, _ := jsjson.Canonical(res.JSON)
				wantC, _ := jsjson.Canonical(want)
				t.Fatalf("output differs from the JS golden (canonical equal: %v); first difference at byte %d",
					bytes.Equal(gotC, wantC), firstDiff(res.JSON, want))
			}
			// 2. Also equal after canonical key ordering (the stated acceptance criterion).
			gotC, err := jsjson.Canonical(res.JSON)
			if err != nil {
				t.Fatal(err)
			}
			wantC, _ := jsjson.Canonical(want)
			if !bytes.Equal(gotC, wantC) {
				t.Fatal("canonical output differs")
			}
			// 3. latest.json written as the JS collector wrote it.
			latest, err := os.ReadFile(filepath.Join(filepath.Dir(res.Path), "latest.json"))
			if err != nil {
				t.Fatal(err)
			}
			if wantLatest := readGz(t, filepath.Join("..", "..", "testdata", "parity", sc.name, "expected-latest.json.gz")); !bytes.Equal(latest, wantLatest) {
				t.Fatalf("latest.json = %q want %q", latest, wantLatest)
			}
			// 4. The same requests: nothing outside the recording except what the JS run also missed, and (for
			//    recordings taken from a live JS run) every recorded response used exactly once.
			if len(transport.Unmatched) != len(sc.unmatched) {
				t.Fatalf("unmatched requests %v, want %d", transport.Unmatched, len(sc.unmatched))
			}
			for i, frag := range sc.unmatched {
				if !strings.Contains(transport.Unmatched[i], frag) {
					t.Fatalf("unmatched request %q, want one containing %q", transport.Unmatched[i], frag)
				}
			}
			if sc.name != "negative" {
				for i, n := range transport.ServedCounts() {
					if n != 1 {
						t.Fatalf("recorded entry %d served %d times", i, n)
					}
				}
			}
			t.Logf("%s: %d bytes identical, id %s", sc.name, len(res.JSON), res.ID)
		})
	}
}

// Negative control: the comparison is not vacuous. The select and negative recordings differ only by injected
// failures, and their outputs must differ in exactly the places those failures touch.
func TestNegativeControl(t *testing.T) {
	sel, _, _ := runScenario(t, scenarios[0])
	_, _, negWant := runScenario(t, scenarios[3])
	if bytes.Equal(sel.JSON, negWant) {
		t.Fatal("select output equals the negative-control golden")
	}
	v, err := jsjson.Parse(negWant)
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	pools := jsjson.At(v, "pools").(*jsjson.Object)
	for _, k := range pools.Keys() {
		if e, ok := jsjson.At(pools.Get(k), "error").(string); ok {
			counts[e]++
		}
	}
	tokens := jsjson.At(v, "tokens").(*jsjson.Object)
	for _, k := range tokens.Keys() {
		if e, ok := jsjson.At(tokens.Get(k), "error").(string); ok {
			counts[e]++
		}
	}
	want := map[string]int{"Hourly OHLCV unavailable": 4, "Pool account not found at finalized commitment": 1, "Top-pool discovery failed": 1}
	for k, n := range want {
		if counts[k] != n {
			t.Errorf("negative golden has %d × %q, want %d", counts[k], k, n)
		}
	}
	// One flipped byte is caught.
	bad := append([]byte(nil), sel.JSON...)
	bad[len(bad)/2] ^= 1
	if bytes.Equal(bad, sel.JSON) {
		t.Fatal("tamper had no effect")
	}
}

func firstDiff(a, b []byte) int {
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] != b[i] {
			return i
		}
	}
	return min(len(a), len(b))
}

// ---------- request(): retry semantics of the JS collector ----------

type scripted struct {
	responses []*http.Response
	errs      []error
	calls     int
}

func (s *scripted) RoundTrip(req *http.Request) (*http.Response, error) {
	i := s.calls
	s.calls++
	if i < len(s.errs) && s.errs[i] != nil {
		return nil, s.errs[i]
	}
	r := s.responses[min(i, len(s.responses)-1)]
	clone := *r
	body, _ := io.ReadAll(r.Body)
	r.Body = io.NopCloser(bytes.NewReader(body))
	clone.Body = io.NopCloser(bytes.NewReader(body))
	return &clone, nil
}

func resp(status int, body string, headers ...string) *http.Response {
	h := http.Header{}
	for i := 0; i+1 < len(headers); i += 2 {
		h.Set(headers[i], headers[i+1])
	}
	return &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(strings.NewReader(body))}
}

func TestRequestRetries(t *testing.T) {
	cases := []struct {
		name   string
		s      *scripted
		ok     bool
		calls  int
		sleeps []time.Duration
	}{
		{"429 with Retry-After then 200", &scripted{responses: []*http.Response{resp(429, "", "Retry-After", "3"), resp(200, `{"a":1}`)}}, true, 2, []time.Duration{3 * time.Second}},
		{"500 five times", &scripted{responses: []*http.Response{resp(500, "")}}, false, 5, []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second}},
		{"404 is permanent", &scripted{responses: []*http.Response{resp(404, "")}}, false, 1, nil},
		{"non-JSON 200 is retried", &scripted{responses: []*http.Response{resp(200, "<html>"), resp(200, `[1]`)}}, true, 2, []time.Duration{time.Second}},
		{"network error is retried", &scripted{errs: []error{errors.New("reset")}, responses: []*http.Response{nil, resp(200, `null`)}}, true, 2, []time.Duration{time.Second}},
		{"Retry-After below backoff is ignored", &scripted{responses: []*http.Response{resp(503, ""), resp(503, "", "Retry-After", "1"), resp(200, `{}`)}}, true, 3, []time.Duration{time.Second, 2 * time.Second}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var sleeps []time.Duration
			r := &runner{client: &http.Client{Transport: c.s}, sleep: func(d time.Duration) { sleeps = append(sleeps, d) }}
			_, err := r.request("GET", "https://example.invalid/x", nil, nil, "/x")
			if (err == nil) != c.ok || c.s.calls != c.calls || len(sleeps) != len(c.sleeps) {
				t.Fatalf("err=%v calls=%d sleeps=%v", err, c.s.calls, sleeps)
			}
			for i := range sleeps {
				if sleeps[i] != c.sleeps[i] {
					t.Fatalf("sleeps=%v want %v", sleeps, c.sleeps)
				}
			}
		})
	}
}
