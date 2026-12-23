VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
LDFLAGS := -s -w -X github.com/Orestmega/flotilla/internal/version.Version=$(VERSION) \
                 -X github.com/Orestmega/flotilla/internal/version.Commit=$(COMMIT)

.PHONY: all build run snapshot test test-short test-ui race cover lint fmt cluster-up cluster-down clean

all: lint test build

## build: compile the flotilla binary into ./bin
build:
	go build -ldflags "$(LDFLAGS)" -o bin/ ./cmd/flotilla

## run: build and start flotilla on this computer (opens the dashboard)
run: build
	./bin/flotilla

## snapshot: build release archives for all platforms locally (needs goreleaser)
snapshot:
	goreleaser release --snapshot --clean

## test: run all tests, including the end-to-end cluster test
test:
	go test ./...

## test-short: run unit tests only
test-short:
	go test -short ./...

## test-ui: run the tests of the dashboard's JavaScript (needs Node.js 22 or newer)
test-ui:
	node --test "pkg/ui/jstest/*.test.mjs"

## race: run tests with the race detector
race:
	go test -race ./...

## cover: write a coverage report to coverage.out
cover:
	go test -short -coverprofile=coverage.out ./pkg/... ./internal/...
	go tool cover -func=coverage.out | tail -n 1

## lint: run golangci-lint
lint:
	golangci-lint run

## fmt: format the code
fmt:
	gofmt -w .

## cluster-up: build and start a local multi-node dev cluster (1 server + 3 agents)
cluster-up: build
	./scripts/dev-cluster.sh up

## cluster-down: stop the local cluster
cluster-down:
	./scripts/dev-cluster.sh down

clean:
	rm -rf bin .cluster flotilla-data coverage.out
