# Sift — see docs/02-agent-instructions.md §Commands.

GO      ?= go
PKG     := ./cmd/sift
EXE     := $(if $(filter Windows_NT,$(OS)),.exe,)
BIN     := bin/sift$(EXE)
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
# The commit and its time, for Settings › About › Build. Stamped rather than
# left to Go's vcs.* settings because the image's build context has no .git.
COMMIT      ?= $(shell git rev-parse HEAD 2>/dev/null)
COMMIT_TIME ?= $(shell git log -1 --format=%cI 2>/dev/null)
WEBPKG  := github.com/Muath-Hamad/sift/internal/web
LDFLAGS := -s -w -X main.version=$(VERSION) -X $(WEBPKG).buildCommit=$(COMMIT) -X $(WEBPKG).buildCommitTime=$(COMMIT_TIME)

.PHONY: build test lint run image size clean css e2e shot gallery

# Browser-level UI tests and the page inspector. Everything under e2e/ is
# behind the `e2e` build tag, so `go build ./...`, `go test ./...` and the
# shipped binary never see it or chromedp. See e2e/README.md.
BASE     ?= http://localhost:8080
PASSWORD ?= demo
PAGE     ?= /
OUT      ?= shot.png

# app.css is generated: design/tokens.css + design/components.css (the
# design pass's deliverables, verbatim) + app-extra.css. Edit those, not
# app.css. See docs/05-design-spec.md §12.
css:
	cat design/tokens.css design/components.css internal/web/static/app-extra.css > internal/web/static/app.css

build: css
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags="$(LDFLAGS)" -o $(BIN) $(PKG)

# Every package is measured across the whole module (a store query
# exercised only by a web test still counts) and scripts/coverage-gate.sh
# fails the build when a package drops under its floor (task 7.6).
COVER ?= cover.out
test: css
	$(GO) test -coverpkg=./internal/...,./cmd/... -coverprofile=$(COVER) ./...
	@sh scripts/coverage-gate.sh $(COVER)

# The same profile, opened per function: what no test reaches.
cover-gaps: test
	@$(GO) tool cover -func=$(COVER) | awk '$$3 == "0.0%"' | sed 's/github.com\/Muath-Hamad\/sift\///'

# staticcheck is required, not optional (task 10.6): a lint that skipped
# itself when the tool was missing let chains pass unchecked. It is found
# on PATH or where `go install` puts it; its configuration is
# staticcheck.conf. The browser tests sit behind the e2e tag and are
# vetted and checked too.
STATICCHECK ?= $(or $(shell command -v staticcheck 2>/dev/null),$(shell $(GO) env GOPATH)/bin/staticcheck$(EXE))

lint:
	@test -x "$(STATICCHECK)" || { echo "make lint needs staticcheck, which is not installed. Install it with: go install honnef.co/go/tools/cmd/staticcheck@latest"; exit 1; }
	$(GO) vet ./...
	$(GO) vet -tags e2e ./e2e/...
	"$(STATICCHECK)" ./...
	"$(STATICCHECK)" -tags e2e ./e2e/...

# Loads .env if present, then runs the server from source.
run:
	@set -a; [ -f .env ] && . ./.env; set +a; $(GO) run $(PKG)

image:
	docker build --build-arg VERSION=$(VERSION) --build-arg COMMIT=$(COMMIT) --build-arg COMMIT_TIME=$(COMMIT_TIME) -t sift:dev -t sift:latest .

# Prints binary size, and image size if `make image` has been run, in
# bytes and in decimal megabytes (1 MB = 1 000 000 bytes, the unit of the
# ≤ 20 MB image budget and of docs/PERF.md) — never MiB labelled MB.
size: build
	@ls -l $(BIN) | awk '{printf "binary: %d bytes = %.2f MB (1 MB = 1000000 bytes)\n", $$5, $$5/1000000}'
	@sz=$$(docker image inspect sift:dev --format '{{.Size}}' 2>/dev/null); \
	 if [ -n "$$sz" ]; then echo "$$sz" | awk '{printf "image:  %d bytes = %.2f MB (1 MB = 1000000 bytes)\n", $$1, $$1/1000000}'; else echo "image:  not built yet (make image)"; fi

# Drives the real UI in a headless Chrome/Edge against an in-process
# server. Skips itself with one sentence when no browser is installed;
# point SIFT_E2E_BROWSER at one to override detection.
e2e:
	$(GO) test -tags e2e -count=1 ./e2e/...

# Photographs every view, desktop and phone, into GALLERY for a design
# review (task 11.1); THEMES lists the themes to walk, comma-separated.
GALLERY ?= e2e/out/gallery
THEMES  ?= default
gallery:
	SIFT_E2E_GALLERY="$(abspath $(GALLERY))" SIFT_E2E_GALLERY_THEMES="$(THEMES)" $(GO) test -tags e2e -count=1 -timeout 30m -run TestGallery ./e2e/

# Photographs one page of a running server:
#   make shot PAGE=/submissions/01M1… OUT=out.png
# PAGE, not PATH: a command-line PATH= replaces the shell's PATH and no
# recipe would run at all. SHOT_FLAGS passes the rest (-text, -html, -wait…).
#
# The two exports stop an MSYS shell from rewriting /submissions/… into a
# Windows file path on its way to go.exe; they are inert everywhere else.
# From Git Bash that rewrite hits the make command line itself, so there
# write PAGE without the leading slash: PAGE=submissions/01M1…
shot: export MSYS_NO_PATHCONV := 1
shot: export MSYS2_ARG_CONV_EXCL := *
shot:
	$(GO) run -tags e2e ./e2e/shot -base "$(BASE)" -password "$(PASSWORD)" -path "$(PAGE)" -out "$(OUT)" $(SHOT_FLAGS)

clean:
	rm -rf bin
