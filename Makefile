.PHONY: build test lint bench clean size-check

BINARY := bin/bbstack
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo 0.1.0-dev)
LDFLAGS := -s -w -X github.com/b92c/bbstack/internal/cli.Version=$(VERSION) -X github.com/b92c/bbstack/internal/cli.Commit=$(shell git rev-parse --short HEAD 2>/dev/null || echo dev)

build:
	@mkdir -p bin
	CGO_ENABLED=0 go build -ldflags="$(LDFLAGS)" -o $(BINARY) ./cmd/bbstack

size-check: build
	@SIZE=$$(stat -f%z $(BINARY) 2>/dev/null || stat -c%s $(BINARY)); \
	MAX=26214400; \
	echo "Binary size: $$SIZE bytes (limit: $$MAX bytes)"; \
	if [ $$SIZE -gt $$MAX ]; then echo "ERROR: binary exceeds 25 MB"; exit 1; fi

test:
	CGO_ENABLED=0 go test -race ./...

lint:
	golangci-lint run

bench:
	CGO_ENABLED=0 go test -bench=. -benchmem ./internal/storage/... ./internal/retrieval/...

clean:
	rm -rf bin/
