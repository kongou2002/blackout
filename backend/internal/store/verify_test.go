package store

import (
	"os"
	"testing"
)

func TestFrozenSnapshotIDVerifies(t *testing.T) {
	raw, err := os.ReadFile("../../../public/data/2026-12-12-19h-071cc0aa.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyID(raw); err != nil {
		t.Fatal(err)
	}
	e, err := parse(raw)
	if err != nil || e.ID != "2026-12-12-19h-071cc0aa" || e.Kind != "full" {
		t.Fatal(e, err)
	}
}
