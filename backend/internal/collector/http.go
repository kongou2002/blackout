package collector

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"blackout/backend/internal/jsjson"
)

// permanentError is an HTTP status that is not retried (anything but 429 and 5xx).
type permanentError struct{ msg string }

func (e *permanentError) Error() string { return e.msg }

// request mirrors the JS collector's request(): up to five attempts, exponential backoff from one second,
// Retry-After honoured on 429/5xx, 30 s per attempt, a non-JSON 2xx body counts as a retryable failure.
func (r *runner) request(method, url string, body []byte, headers map[string]string, label string) (any, error) {
	for attempt := 0; ; attempt++ {
		delay := time.Second << attempt
		value, retryAfter, err := r.attempt(method, url, body, headers, label)
		if err == nil {
			return value, nil
		}
		var perm *permanentError
		if errors.As(err, &perm) || attempt >= 4 {
			return nil, fmt.Errorf("%s: %s", label, err.Error())
		}
		if jsjson.IsFinite(retryAfter) && retryAfter > 0 {
			if d := time.Duration(retryAfter * float64(time.Second)); d > delay {
				delay = d
			}
		}
		r.sleep(delay)
	}
}

func (r *runner) attempt(method, url string, body []byte, headers map[string]string, label string) (any, float64, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, reader)
	if err != nil {
		return nil, 0, &permanentError{err.Error()}
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := r.client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		raw, err := io.ReadAll(resp.Body)
		if err != nil {
			return nil, 0, err
		}
		value, err := jsjson.Parse(jsjson.DecodeUTF8(raw))
		if err != nil {
			return nil, 0, err
		}
		return value, 0, nil
	}
	io.Copy(io.Discard, resp.Body)
	msg := fmt.Sprintf("%s HTTP %d", label, resp.StatusCode)
	if resp.StatusCode == 429 || resp.StatusCode >= 500 {
		retryAfter := 0.0
		if h, ok := resp.Header["Retry-After"]; ok && len(h) > 0 {
			retryAfter = jsjson.ToNumber(strings.Join(h, ", "))
		}
		return nil, retryAfter, errors.New(msg)
	}
	return nil, 0, &permanentError{msg}
}

// ---------- replay ----------

// Recording is the format written by the JS recording shim: the frozen clock (ms) and the final response to
// every request, keyed by method, URL and exact body.
type Recording struct {
	Now     int64 `json:"now"`
	Entries []struct {
		Method string  `json:"method"`
		URL    string  `json:"url"`
		Body   *string `json:"body"`
		Status int     `json:"status"`
		Text   string  `json:"text"`
	} `json:"entries"`
}

// LoadRecording reads a recording file.
func LoadRecording(path string) (*Recording, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if strings.HasSuffix(path, ".gz") {
		if raw, err = gunzip(raw); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
	}
	var rec Recording
	if err := json.Unmarshal(raw, &rec); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &rec, nil
}

func gunzip(raw []byte) ([]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	return io.ReadAll(zr)
}

// ReplayTransport serves recorded responses (in order per key; the last one repeats) and HTTP 404 for anything
// that was not recorded. Unmatched requests are kept for diagnostics.
type ReplayTransport struct {
	mu        sync.Mutex
	queues    map[string][]int
	served    map[string]int
	rec       *Recording
	Unmatched []string
}

// NewReplayTransport indexes a recording.
func NewReplayTransport(rec *Recording) *ReplayTransport {
	t := &ReplayTransport{queues: map[string][]int{}, served: map[string]int{}, rec: rec}
	for i, e := range rec.Entries {
		body := ""
		if e.Body != nil {
			body = *e.Body
		}
		key := e.Method + " " + e.URL + " " + body
		t.queues[key] = append(t.queues[key], i)
	}
	return t
}

// ServedCounts returns, for every recorded entry, how many requests it answered.
func (t *ReplayTransport) ServedCounts() []int {
	t.mu.Lock()
	defer t.mu.Unlock()
	counts := make([]int, len(t.rec.Entries))
	for key, queue := range t.queues {
		n := t.served[key]
		for i, idx := range queue {
			switch {
			case i < len(queue)-1 && n > i:
				counts[idx] = 1
			case i == len(queue)-1 && n > i:
				counts[idx] = n - i
			}
		}
	}
	return counts
}

// RoundTrip implements http.RoundTripper.
func (t *ReplayTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	body := ""
	if req.Body != nil {
		raw, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		body = string(raw)
	}
	key := req.Method + " " + req.URL.String() + " " + body
	t.mu.Lock()
	queue, ok := t.queues[key]
	n := t.served[key]
	t.served[key] = n + 1
	if !ok {
		t.Unmatched = append(t.Unmatched, key)
	}
	t.mu.Unlock()
	status, text := 404, "not recorded"
	if ok {
		if n >= len(queue) {
			n = len(queue) - 1
		}
		e := t.rec.Entries[queue[n]]
		status, text = e.Status, e.Text
	}
	return &http.Response{
		StatusCode: status, Status: fmt.Sprintf("%d", status), Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
		Header:  http.Header{"Content-Type": []string{"application/json"}},
		Body:    io.NopCloser(strings.NewReader(text)),
		Request: req, ContentLength: int64(len(text)),
	}, nil
}
