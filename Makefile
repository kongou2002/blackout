# Blackout: Go backend (collector + smoke test) and a static Vite + TypeScript site.
GO ?= go
BIN := backend/bin

.PHONY: test test-web test-go smoke smoke-live parity build build-go build-linux refresh dev preview clean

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

build-linux:                            ## static linux/amd64 binaries
	cd backend && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build -trimpath -o bin/refresh-linux-amd64 ./cmd/refresh
	cd backend && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build -trimpath -o bin/smoke-linux-amd64 ./cmd/smoke

refresh: build-go                       ## new snapshot with fresh cohorts (ARGS="-keep-latest" or ARGS="public/data/<id>.json")
	$(BIN)/refresh $(ARGS)

dev:
	npm run dev

preview:
	npm run preview

clean:
	rm -rf $(BIN) dist
