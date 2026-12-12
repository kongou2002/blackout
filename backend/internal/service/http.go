// Package service is blackoutd: it serves the snapshot store over HTTP and refreshes it on a budgeted schedule.
package service

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"blackout/backend/internal/store"
)

// Handler serves, under prefix (e.g. "/blackout"):
//
//	GET /latest.json          the latest snapshot's id, kind, window and the list of stored snapshots (max-age 60)
//	GET /snapshots/<id>.json  a snapshot (immutable: its id hashes its content)
//	GET /healthz              status: latest age, last runs, schedule and budget
//
// Responses are gzip-encoded when the client accepts it, carry ETags, and allow CORS from the configured origins.
type Handler struct {
	Store   *store.Store
	Prefix  string
	Origins map[string]bool
	Status  func() any // healthz document
	Now     func() time.Time
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	hdr := w.Header()
	hdr.Set("Vary", "Origin, Accept-Encoding")
	hdr.Set("X-Content-Type-Options", "nosniff")
	if origin := r.Header.Get("Origin"); origin != "" && h.Origins[origin] {
		hdr.Set("Access-Control-Allow-Origin", origin)
		hdr.Set("Access-Control-Allow-Methods", "GET, HEAD, OPTIONS")
		hdr.Set("Access-Control-Max-Age", "86400")
		hdr.Set("Access-Control-Expose-Headers", "ETag, Date")
	}
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		hdr.Set("Allow", "GET, HEAD, OPTIONS")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	path, ok := strings.CutPrefix(r.URL.Path, h.Prefix)
	if !ok {
		http.NotFound(w, r)
		return
	}
	idx := h.Store.Current()
	switch {
	case path == "/latest.json":
		serve(w, r, idx.LatestJSON, idx.LatestGzip, idx.LatestETag, "public, max-age=60, stale-while-revalidate=300")
	case strings.HasPrefix(path, "/snapshots/") && strings.HasSuffix(path, ".json"):
		id := strings.TrimSuffix(strings.TrimPrefix(path, "/snapshots/"), ".json")
		e := idx.Entries[id]
		if !store.IDPattern.MatchString(id) || e == nil {
			http.Error(w, "unknown snapshot", http.StatusNotFound)
			return
		}
		serve(w, r, e.Raw, e.Gzip, e.ETag, "public, max-age=31536000, immutable")
	case path == "/healthz":
		raw, _ := json.MarshalIndent(h.Status(), "", " ")
		hdr.Set("Content-Type", "application/json")
		hdr.Set("Cache-Control", "no-store")
		w.Write(append(raw, '\n'))
	default:
		http.NotFound(w, r)
	}
}

func serve(w http.ResponseWriter, r *http.Request, raw, gz []byte, etag, cache string) {
	hdr := w.Header()
	hdr.Set("Content-Type", "application/json; charset=utf-8")
	hdr.Set("Cache-Control", cache)
	hdr.Set("ETag", etag)
	if match := r.Header.Get("If-None-Match"); match != "" && (match == etag || match == "W/"+etag || match == "*") {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	body := raw
	if acceptsGzip(r.Header.Get("Accept-Encoding")) {
		hdr.Set("Content-Encoding", "gzip")
		body = gz
	}
	hdr.Set("Content-Length", strconv.Itoa(len(body)))
	if r.Method == http.MethodHead {
		return
	}
	w.Write(body)
}

func acceptsGzip(accept string) bool {
	for _, part := range strings.Split(accept, ",") {
		name, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		if strings.EqualFold(strings.TrimSpace(name), "gzip") {
			return !strings.Contains(strings.ReplaceAll(params, " ", ""), "q=0") || strings.Contains(params, "q=0.")
		}
	}
	return false
}
