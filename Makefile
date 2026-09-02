# Sift — see docs/02-agent-instructions.md §Commands.

GO      ?= go
PKG     := ./cmd/sift
EXE     := $(if $(filter Windows_NT,$(OS)),.exe,)
BIN     := bin/sift$(EXE)
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: build test lint run image size clean css

# app.css is generated: design/tokens.css + design/components.css (the
# design pass's deliverables, verbatim) + app-extra.css. Edit those, not
# app.css. See docs/05-design-spec.md §12.
css:
	cat design/tokens.css design/components.css internal/web/static/app-extra.css > internal/web/static/app.css

build: css
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags="$(LDFLAGS)" -o $(BIN) $(PKG)

test: css
	$(GO) test ./...

lint:
	$(GO) vet ./...
	@if command -v staticcheck >/dev/null 2>&1; then staticcheck ./...; else echo "staticcheck not installed; skipped"; fi

# Loads .env if present, then runs the server from source.
run:
	@set -a; [ -f .env ] && . ./.env; set +a; $(GO) run $(PKG)

image:
	docker build --build-arg VERSION=$(VERSION) -t sift:dev -t sift:latest .

# Prints binary size, and image size if `make image` has been run.
size: build
	@ls -l $(BIN) | awk '{printf "binary: %.1f MB\n", $$5/1048576}'
	@sz=$$(docker image inspect sift:dev --format '{{.Size}}' 2>/dev/null); \
	 if [ -n "$$sz" ]; then echo "$$sz" | awk '{printf "image:  %.1f MB\n", $$1/1048576}'; else echo "image:  not built yet (make image)"; fi

clean:
	rm -rf bin
