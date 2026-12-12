package store

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"blackout/backend/internal/jsjson"
	"blackout/backend/internal/testutil"
)

const frozen = "../../../public/data/2026-12-12-19h-071cc0aa.json"

func base(t *testing.T) []byte {
	t.Helper()
	raw, err := testutil.SelectSnapshot("../..")
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func variant(t *testing.T, i int) []byte {
	return testutil.Variant(base(t), i+1, fmt.Sprintf("2026-12-13T%02d:05:00.000Z", i%24), nil)
}

func TestEmptyStoreFallsBackToFrozen(t *testing.T) {
	dir := t.TempDir()
	if _, err := Open(dir, 3, ""); err == nil {
		t.Fatal("an empty store without the frozen snapshot must not open")
	}
	s, err := Open(dir, 3, frozen)
	if err != nil {
		t.Fatal(err)
	}
	idx := s.Current()
	if idx.Latest.ID != "2026-12-12-19h-071cc0aa" || idx.Latest.Kind != "frozen" || idx.Frozen == nil {
		t.Fatalf("latest %+v", idx.Latest)
	}
	var doc struct{ ID, Kind, Frozen string }
	json.Unmarshal(idx.LatestJSON, &doc)
	if doc.ID != idx.Latest.ID || doc.Frozen != doc.ID || doc.Kind != "frozen" {
		t.Fatalf("latest.json %s", idx.LatestJSON)
	}
}

func TestPublishSwapsAtomicallyUnderConcurrentReads(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir, 3, frozen)
	if err != nil {
		t.Fatal(err)
	}
	docs := make([][]byte, 6)
	for i := range docs {
		docs[i] = variant(t, i)
	}
	var stop atomic.Bool
	var wg sync.WaitGroup
	var bad atomic.Int64
	for w := 0; w < 8; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for !stop.Load() {
				idx := s.Current()
				var doc struct {
					ID        string
					Snapshots []struct{ ID string }
				}
				if json.Unmarshal(idx.LatestJSON, &doc) != nil || doc.ID != idx.Latest.ID {
					bad.Add(1)
				}
				for _, x := range doc.Snapshots {
					if idx.Entries[x.ID] == nil {
						bad.Add(1) // listed but not servable
					}
				}
				if !strings.HasPrefix(string(idx.Latest.Raw), `{"id":"`+idx.Latest.ID+`"`) {
					bad.Add(1)
				}
			}
		}()
	}
	for i, doc := range docs {
		e, err := s.Publish(doc)
		if err != nil {
			t.Fatal(err)
		}
		// On disk: latest.json names a complete, valid file.
		var l struct{ ID string }
		raw, _ := os.ReadFile(filepath.Join(dir, "latest.json"))
		json.Unmarshal(raw, &l)
		file, err := os.ReadFile(filepath.Join(dir, "snapshots", l.ID+".json"))
		if l.ID != e.ID || err != nil || VerifyID(file) != nil {
			t.Fatalf("publish %d: latest.json %q, file err %v", i, l.ID, err)
		}
	}
	stop.Store(true)
	wg.Wait()
	if bad.Load() != 0 {
		t.Fatalf("%d inconsistent reads", bad.Load())
	}
	// Pruned to frozen + 3 newest; no temporary files left.
	files, _ := os.ReadDir(filepath.Join(dir, "snapshots"))
	var names []string
	for _, f := range files {
		names = append(names, f.Name())
	}
	if len(names) != 4 || len(s.Current().Order) != 4 {
		t.Fatalf("files after prune: %v", names)
	}
	if s.Current().Latest.ID != testutil.ID(docs[5]) {
		t.Fatal("latest is not the last published")
	}
	// Reopen: same state from disk.
	s2, err := Open(dir, 3, frozen)
	if err != nil || s2.Current().Latest.ID != testutil.ID(docs[5]) || len(s2.Current().Order) != 4 {
		t.Fatalf("reopen: %v", err)
	}
}

func TestCrashLeftoversAndBadFilesAreIgnored(t *testing.T) {
	dir := t.TempDir()
	s, _ := Open(dir, 3, frozen)
	good := variant(t, 1)
	if _, err := s.Publish(good); err != nil {
		t.Fatal(err)
	}
	snap := filepath.Join(dir, "snapshots")
	os.WriteFile(filepath.Join(snap, ".tmp-x.json-123"), good[:100], 0o644)                       // interrupted write
	os.WriteFile(filepath.Join(snap, "2026-12-14-01h-deadbeef.json"), []byte(`{"id":"x"`), 0o644) // corrupt
	os.WriteFile(filepath.Join(dir, "latest.json"), []byte(`{"id":"2026-12-14-01h-deadbeef"}`), 0o644)
	s2, err := Open(dir, 3, frozen)
	if err != nil {
		t.Fatal(err)
	}
	if s2.Current().Latest.ID != testutil.ID(good) || len(s2.Current().Order) != 2 {
		t.Fatalf("latest %s, %d entries", s2.Current().Latest.ID, len(s2.Current().Order))
	}
}

func TestPublishRejectsInvalidSnapshots(t *testing.T) {
	s, _ := Open(t.TempDir(), 3, frozen)
	before := s.Current()
	wrongGenesis := testutil.Variant(base(t), 1, "2026-12-13T01:00:00.000Z", func(o *jsjson.Object) { o.Set("genesis", "EtWTRABZaYq6iMfeYKouRu166VU2xqa1wcaWoxPkrZBG") })
	tampered := []byte(strings.Replace(string(variant(t, 2)), `"schema":2`, `"schema":2,"x":1`, 1))
	shortWindow := testutil.Variant(base(t), 1, "2026-12-13T01:00:00.000Z", func(o *jsjson.Object) { o.Set("start", jsjson.ToNumber(o.Get("start"))+3600) })
	frozenRaw, _ := os.ReadFile(frozen)
	for name, doc := range map[string][]byte{"devnet genesis": wrongGenesis, "content does not match id": tampered,
		"23h window": shortWindow, "not json": []byte("<html>"), "frozen again": frozenRaw} {
		if _, err := s.Publish(doc); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if s.Current() != before {
		t.Fatal("a rejected publish changed the index")
	}
}
