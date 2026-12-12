// Package testutil builds valid snapshot documents for tests.
package testutil

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"time"

	"blackout/backend/internal/jsjson"
)

// SelectSnapshot is the parity "select" golden: a small (30-mint) valid snapshot.
func SelectSnapshot(root string) ([]byte, error) {
	raw, err := os.ReadFile(root + "/testdata/parity/select/expected.json.gz")
	if err != nil {
		return nil, err
	}
	zr, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	return io.ReadAll(zr)
}

// Variant re-dates a snapshot (window moved by shiftHours, capturedAt set) and gives it a correct id.
// mutate, if set, may change the object further before the id is computed.
func Variant(raw []byte, shiftHours int, capturedAt string, mutate func(*jsjson.Object)) []byte {
	v, err := jsjson.Parse(raw)
	if err != nil {
		panic(err)
	}
	o := v.(*jsjson.Object)
	o.Delete("id")
	shift := float64(shiftHours * 3600)
	o.Set("start", jsjson.ToNumber(o.Get("start"))+shift)
	o.Set("end", jsjson.ToNumber(o.Get("end"))+shift)
	o.Set("capturedAt", capturedAt)
	if mutate != nil {
		mutate(o)
	}
	return WithID(o)
}

// WithID serialises o (without id) and prepends the id the collector would give it.
func WithID(o *jsjson.Object) []byte {
	body := jsjson.Stringify(o)
	sum := sha256.Sum256(body)
	end := int64(jsjson.ToNumber(o.Get("end")))
	id := time.Unix(end, 0).UTC().Format("2006-01-02-15") + "h-" + hex.EncodeToString(sum[:])[:8]
	f := jsjson.NewObject()
	f.Set("id", id)
	for _, k := range o.Keys() {
		f.Set(k, o.Get(k))
	}
	return append(jsjson.Stringify(f), '\n')
}

// ID reads a document's id.
func ID(raw []byte) string {
	v, _ := jsjson.Parse(raw)
	id, _ := jsjson.At(v, "id").(string)
	return id
}
