# Blackout: Go backend (collector, smoke test, live service) and a static Vite + TypeScript site.
GO ?= go
BIN := backend/bin

.PHONY: test test-web test-go smoke smoke-live parity build build-go build-linux refresh serve dev preview clean

test: test-web test-go smoke            ## everything offline: TS types + model golden, Go parity/unit tests, dataset smoke

test-web:
	npm run test:web

test-go:
	$(GO) -C backend vet ./...
	$(GO) -C backend test ./...

parity:                                 ## only the JS-vs-Go collector parity replays (verbose)
	$(GO) -C backend test -run 'TestParityWithJSCollector|TestNegativeControl' -v ./internal/collector/

smoke:
	$(GO) -C backend run ./cmd/smoke -root ..

smoke-live:                             ## plus read-only getAccountInfo owner re-verification on mainnet
	$(GO) -C backend run ./cmd/smoke -root .. --live

build: build-go                         ## static site into dist/ and native binaries into backend/bin/
	npm run build

build-go:
	$(GO) -C backend build -o bin/refresh ./cmd/refresh
	$(GO) -C backend build -o bin/smoke ./cmd/smoke
	$(GO) -C backend build -o bin/blackoutd ./cmd/blackoutd

build-linux:                            ## static linux/amd64 binaries (blackoutd is the VPS service: see deploy/)
	cd backend && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build -trimpath -o bin/refresh-linux-amd64 ./cmd/refresh
	cd backend && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build -trimpath -o bin/smoke-linux-amd64 ./cmd/smoke
	cd backend && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build -trimpath -o bin/blackoutd-linux-amd64 ./cmd/blackoutd

refresh: build-go                       ## new snapshot with fresh cohorts (ARGS="-keep-latest" or ARGS="public/data/<id>.json")
	$(BIN)/refresh $(ARGS)

serve: build-go                         ## blackoutd locally, serving only, from .cache/blackoutd (CORS for the Vite dev server)
	BLACKOUT_DATA_DIR=.cache/blackoutd BLACKOUT_FROZEN_FILE=public/data/2026-12-12-19h-071cc0aa.json BLACKOUT_REFRESH=off \
	BLACKOUT_ADDR=127.0.0.1:4180 BLACKOUT_ORIGINS=http://localhost:5173 $(BIN)/blackoutd

dev:
	npm run dev

preview:
	npm run preview

clean:
	rm -rf $(BIN) dist
