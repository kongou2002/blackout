package main

import (
	"bytes"
	"os"
	"testing"
)

// The offline smoke output over the frozen snapshot must match the original scripts/smoke.mjs output line for line.
func TestSmokeMatchesJS(t *testing.T) {
	want, err := os.ReadFile("../../testdata/smoke-offline.txt")
	if err != nil {
		t.Fatal(err)
	}
	var got bytes.Buffer
	if code := run(&got, "../../..", false); code != 0 {
		t.Fatalf("smoke failed:\n%s", got.String())
	}
	if !bytes.Equal(got.Bytes(), want) {
		t.Fatalf("smoke output differs from the JS golden\n--- got\n%s\n--- want\n%s", got.String(), want)
	}
}
