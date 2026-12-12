// Package store keeps the snapshots blackoutd serves: the frozen 2026-12-12 snapshot (pinned) plus the last N
// collected ones, on disk under <data>/snapshots and in memory behind one atomic pointer.
//
// Publishing is atomic at both levels: the snapshot file is written to a temporary name, fsynced and renamed, then
// latest.json is replaced the same way, and only then is the in-memory index swapped. Readers always see either the
// old or the new complete state; a crash leaves at worst an ignored temporary file.
package store

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"blackout/backend/internal/jsjson"
	"blackout/backend/internal/model"
)

// IDPattern is the snapshot id format: <window end, UTC hour>h-<first 8 hex of sha256>.
var IDPattern = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}-\d{2}h-[a-f0-9]{8}$`)

const mainnetGenesis = "5eykt4UsFv8P8NJdTREpY1vzqKqZKvdpKuc147dw2N9d"

// Entry is one stored snapshot with its precomputed encodings.
type Entry struct {
	ID         string `json:"id"`
	Kind       string `json:"kind"` // full | light | frozen
	Start      int64  `json:"start"`
	End        int64  `json:"end"`
	CapturedAt string `json:"capturedAt"`
	Base       string `json:"base,omitempty"` // light: the full snapshot it refreshes
	Raw        []byte `json:"-"`
	Gzip       []byte `json:"-"`
	ETag       string `json:"-"`
}

// Index is an immutable view of the store; swap, never mutate.
type Index struct {
	Latest     *Entry
	Frozen     *Entry
	Entries    map[string]*Entry
	Order      []*Entry // newest first
	LatestJSON []byte   // the /latest.json document
	LatestGzip []byte
	LatestETag string
}

// Store is safe for concurrent readers; writers are serialised.
type Store struct {
	dir, latestPath string
	keep            int
	frozenID        string
	mu              sync.Mutex
	idx             atomic.Pointer[Index]
	Log             func(format string, a ...any)
}

// Open loads <dataDir>/snapshots. frozenFile (optional) is imported and pinned; keep is the number of non-frozen
// snapshots retained.
func Open(dataDir string, keep int, frozenFile string) (*Store, error) {
	if keep < 1 {
		keep = 1
	}
	s := &Store{dir: filepath.Join(dataDir, "snapshots"), latestPath: filepath.Join(dataDir, "latest.json"), keep: keep,
		Log: func(string, ...any) {}}
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return nil, err
	}
	if frozenFile != "" {
		raw, err := os.ReadFile(frozenFile)
		if err != nil {
			return nil, fmt.Errorf("frozen snapshot: %w", err)
		}
		e, err := parse(raw)
		if err != nil {
			return nil, fmt.Errorf("frozen snapshot %s: %w", frozenFile, err)
		}
		s.frozenID = e.ID
		if _, err := os.Stat(s.path(e.ID)); err != nil {
			if err := writeAtomic(s.dir, e.ID+".json", raw); err != nil {
				return nil, err
			}
		}
	}
	entries := map[string]*Entry{}
	files, err := os.ReadDir(s.dir)
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		name := f.Name()
		id := strings.TrimSuffix(name, ".json")
		if !f.Type().IsRegular() || !strings.HasSuffix(name, ".json") || !IDPattern.MatchString(id) {
			continue // temporary or foreign files
		}
		raw, err := os.ReadFile(filepath.Join(s.dir, name))
		if err != nil {
			return nil, err
		}
		e, err := parse(raw)
		if err != nil || e.ID != id {
			s.Log("store: ignoring %s: %v", name, err)
			continue
		}
		if id == s.frozenID {
			e.Kind = "frozen"
		}
		entries[id] = e
	}
	latestID := ""
	if raw, err := os.ReadFile(s.latestPath); err == nil {
		var l struct{ ID string }
		if json.Unmarshal(raw, &l) == nil {
			latestID = l.ID
		}
	}
	if entries[latestID] == nil {
		latestID = ""
	}
	s.idx.Store(s.build(entries, latestID))
	if s.Current().Latest == nil {
		return nil, errors.New("store is empty: give the frozen snapshot (BLACKOUT_FROZEN_FILE) or a collected one")
	}
	return s, nil
}

// Current returns the live index.
func (s *Store) Current() *Index { return s.idx.Load() }

// Path is the file of a stored snapshot.
func (s *Store) Path(id string) string { return s.path(id) }

func (s *Store) path(id string) string { return filepath.Join(s.dir, id+".json") }

// LatestFull is the newest full (or frozen) snapshot: the base for light refreshes.
func (idx *Index) LatestFull() *Entry {
	for _, e := range idx.Order {
		if e.Kind != "light" {
			return e
		}
	}
	return nil
}

// LatestCollected is the newest non-frozen snapshot, or nil.
func (idx *Index) LatestCollected() *Entry {
	for _, e := range idx.Order {
		if e.Kind != "frozen" {
			return e
		}
	}
	return nil
}

// Publish validates a snapshot document, stores it, makes it latest and prunes old snapshots.
func (s *Store) Publish(raw []byte) (*Entry, error) {
	e, err := parse(raw)
	if err != nil {
		return nil, err
	}
	if e.ID == s.frozenID {
		return nil, errors.New("the frozen snapshot is already stored")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := writeAtomic(s.dir, e.ID+".json", raw); err != nil {
		return nil, err
	}
	if err := writeAtomic(filepath.Dir(s.latestPath), filepath.Base(s.latestPath), []byte(`{"id":"`+e.ID+`"}`+"\n")); err != nil {
		return nil, err
	}
	old := s.Current()
	entries := make(map[string]*Entry, len(old.Entries)+1)
	for id, x := range old.Entries {
		entries[id] = x
	}
	entries[e.ID] = e
	next := s.build(entries, e.ID)
	// Prune: keep the frozen snapshot, the base of a light latest, and the newest `keep` collected ones (the new
	// latest always among them).
	kept, pruned := map[string]*Entry{}, []string{}
	n := 0
	base := ""
	if e.Kind == "light" {
		base = e.Base
	}
	for _, x := range next.Order {
		switch {
		case x.Kind == "frozen", x.ID == base:
			kept[x.ID] = x
		case x.ID == e.ID, n < s.keep:
			kept[x.ID] = x
			n++
		default:
			pruned = append(pruned, x.ID)
		}
	}
	if len(pruned) > 0 {
		next = s.build(kept, e.ID)
	}
	s.idx.Store(next)
	for _, id := range pruned {
		if err := os.Remove(s.path(id)); err != nil && !errors.Is(err, os.ErrNotExist) {
			s.Log("store: prune %s: %v", id, err)
		}
	}
	return e, nil
}

func (s *Store) build(entries map[string]*Entry, latestID string) *Index {
	idx := &Index{Entries: entries}
	for _, e := range entries {
		if e.Kind == "frozen" {
			idx.Frozen = e
		}
		idx.Order = append(idx.Order, e)
	}
	sort.Slice(idx.Order, func(i, j int) bool {
		a, b := idx.Order[i], idx.Order[j]
		if a.End != b.End {
			return a.End > b.End
		}
		if a.CapturedAt != b.CapturedAt {
			return a.CapturedAt > b.CapturedAt
		}
		return a.ID > b.ID
	})
	switch {
	case latestID != "":
		idx.Latest = entries[latestID]
	case idx.LatestCollected() != nil:
		idx.Latest = idx.LatestCollected()
	default:
		idx.Latest = idx.Frozen
		if idx.Latest == nil && len(idx.Order) > 0 {
			idx.Latest = idx.Order[0]
		}
	}
	if idx.Latest != nil {
		type item struct {
			ID         string `json:"id"`
			Kind       string `json:"kind"`
			End        int64  `json:"end"`
			CapturedAt string `json:"capturedAt"`
			Base       string `json:"base,omitempty"`
		}
		doc := struct {
			ID         string `json:"id"`
			Kind       string `json:"kind"`
			CapturedAt string `json:"capturedAt"`
			Start      int64  `json:"start"`
			End        int64  `json:"end"`
			Base       string `json:"base,omitempty"`
			Frozen     string `json:"frozen,omitempty"`
			Snapshots  []item `json:"snapshots"`
		}{ID: idx.Latest.ID, Kind: idx.Latest.Kind, CapturedAt: idx.Latest.CapturedAt, Start: idx.Latest.Start,
			End: idx.Latest.End, Base: idx.Latest.Base}
		if idx.Frozen != nil {
			doc.Frozen = idx.Frozen.ID
		}
		for _, e := range idx.Order {
			doc.Snapshots = append(doc.Snapshots, item{e.ID, e.Kind, e.End, e.CapturedAt, e.Base})
		}
		raw, _ := json.Marshal(doc)
		idx.LatestJSON = append(raw, '\n')
		idx.LatestGzip = gz(idx.LatestJSON)
		sum := sha256.Sum256(idx.LatestJSON)
		idx.LatestETag = `"` + hex.EncodeToString(sum[:8]) + `"`
	}
	return idx
}

// parse validates a snapshot document: schema 2, mainnet genesis, a 24-hour window, non-empty cohorts and pools,
// every cohort mint present, and an id that matches the window end and the sha256 of the document without the id.
func parse(raw []byte) (*Entry, error) {
	var snap model.Snapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return nil, fmt.Errorf("not a snapshot: %w", err)
	}
	switch {
	case snap.Schema != 2:
		return nil, errors.New("schema is not 2")
	case snap.Genesis != mainnetGenesis:
		return nil, errors.New("not verified against Solana mainnet")
	case snap.End-snap.Start != 86400 || snap.End%3600 != 0:
		return nil, errors.New("window is not 24 completed hours")
	case len(snap.Cohorts) == 0 || len(snap.Pools) == 0:
		return nil, errors.New("empty cohorts or pools")
	case !IDPattern.MatchString(snap.ID):
		return nil, errors.New("bad id")
	}
	for _, c := range snap.Cohorts {
		for _, m := range c.Mints {
			if _, ok := snap.Tokens[m]; !ok {
				return nil, errors.New("cohort mint without a token record")
			}
		}
	}
	if err := VerifyID(raw); err != nil {
		return nil, err
	}
	e := &Entry{ID: snap.ID, Kind: "full", Start: snap.Start, End: snap.End, CapturedAt: snap.CapturedAt, Raw: raw}
	var extra struct {
		Refresh *struct {
			Kind string `json:"kind"`
			Base string `json:"base"`
		} `json:"refresh"`
	}
	if json.Unmarshal(raw, &extra) == nil && extra.Refresh != nil && extra.Refresh.Kind == "light" {
		e.Kind, e.Base = "light", extra.Refresh.Base
	}
	e.Gzip = gz(raw)
	e.ETag = `"` + e.ID + `"`
	return e, nil
}

// VerifyID recomputes the id: the window-end hour and the sha256 of the document without its id member.
func VerifyID(raw []byte) error {
	v, err := jsjson.Parse(raw)
	if err != nil {
		return err
	}
	obj, ok := v.(*jsjson.Object)
	if !ok {
		return errors.New("not an object")
	}
	id, _ := obj.Get("id").(string)
	obj.Delete("id")
	sum := sha256.Sum256(jsjson.Stringify(obj))
	end := int64(jsjson.ToNumber(obj.Get("end")))
	want := time.Unix(end, 0).UTC().Format("2006-01-02-15") + "h-" + hex.EncodeToString(sum[:])[:8]
	if id != want {
		return fmt.Errorf("id %s does not match its content (%s)", id, want)
	}
	return nil
}

func gz(raw []byte) []byte {
	var b bytes.Buffer
	w, _ := gzip.NewWriterLevel(&b, gzip.BestCompression)
	w.Write(raw)
	w.Close()
	return b.Bytes()
}

// writeAtomic writes dir/name via a temporary file, fsync and rename, then fsyncs the directory.
func writeAtomic(dir, name string, data []byte) error {
	f, err := os.CreateTemp(dir, ".tmp-"+name+"-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err := io.Copy(f, bytes.NewReader(data)); err != nil {
		f.Close()
		return err
	}
	if err := f.Chmod(0o644); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, filepath.Join(dir, name)); err != nil {
		return err
	}
	if d, err := os.Open(dir); err == nil {
		d.Sync()
		d.Close()
	}
	return nil
}
