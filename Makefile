# Sift — see docs/02-agent-instructions.md §Commands.

GO      ?= go
PKG     := ./cmd/sift
EXE     := $(if $(filter Windows_NT,$(OS)),.exe,)
BIN     := bin/sift$(EXE)
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: build test lint run image size clean

build:
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags="$(LDFLAGS)" -o $(BIN) $(PKG)

test:
	$(GO) test ./...

lint:
	$(GO) vet ./...
	@if command -v staticcheck >/dev/null 2>&1; then staticcheck ./...; else echo "staticcheck not installed; skipped"; fi

# Loads .env if present, then runs the server from source.
run:
	@set -a; [ -f .env ] && . ./.env; set +a; $(GO) run $(PKG)

image:
	docker build -t sift:dev .

# Prints binary size, and image size if `make image` has been run.
size: build
	@ls -l $(BIN) | awk '{printf "binary: %.1f MB\n", $$5/1048576}'
	@docker image inspect sift:dev --format '{{.Size}}' 2>/dev/null | awk '{printf "image:  %.1f MB\n", $$1/1048576}' || echo "image:  not built yet (make image)"

clean:
	rm -rf bin
