.PHONY: build install test test-v test-integration test-all lint fmt fmt-check fix check clean run debug

build:
	go build -o mcpmu ./cmd/mcpmu

install: build
	mkdir -p ~/.local/bin
	cp mcpmu ~/.local/bin/mcpmu
	codesign --force --sign - ~/.local/bin/mcpmu

test:
	go test -race ./...

test-v:
	go test -race -v ./...

test-integration:
	go test -tags=integration -race ./...

test-all:
	go test -tags=integration -race -timeout=5m ./...

# Match .github/workflows/test.yml. Isolate analysis data from other linter versions.
LINT_VERSION := v2.12.2
LINT_GO := go1.26.2
lint:
	GOLANGCI_LINT_CACHE="$(shell go env GOCACHE)/mcpmu-lint-$(LINT_VERSION)-$(LINT_GO)" \
	GOTOOLCHAIN=$(LINT_GO) go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(LINT_VERSION) run ./...

fix:
	go fix ./...

fmt:
	gofmt -w .

fmt-check:
	@test -z "$$(gofmt -l .)" || (echo "gofmt needed on:"; gofmt -l .; exit 1)

check: fix fmt-check lint test

clean:
	rm -f mcpmu
	go clean -testcache
run:
	go run ./cmd/mcpmu

debug:
	go run ./cmd/mcpmu --debug
