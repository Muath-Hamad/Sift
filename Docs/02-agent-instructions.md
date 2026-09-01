# Sift — Instructions for AI Agents

Read this file completely before touching the repository. It is the contract for how this project is built. When it conflicts with your defaults, this file wins. When it conflicts with the owner's explicit instruction in the current session, the owner wins.

## What you are building

Sift is a self-hosted, single-admin web service that ingests debug-log reports from an Android app (Signal-format logs, exact grammar), parses them, detects crashes and errors, and lets the admin browse, search, and analyze them. It ships as one container that exposes one configurable port and writes to one data directory.

The full design is in `03-system-architecture.md`. The ordered build plan is in `04-tasks.md`. The visual spec is in `05-design-spec.md`. The business framing is in `01-product-pitch.md`. Do not re-derive architecture that those documents already settle; if you believe a settled decision is wrong, say so and wait for the owner instead of silently diverging.

## Non-negotiable constraints

These are product requirements, not preferences.

1. **Footprint.** Target ≤ 30 MB idle RSS and ≤ 20 MB container image. Every dependency must justify itself. If a feature cannot be built within these limits, flag it rather than blow the budget.
2. **Single static binary.** Go, `CGO_ENABLED=0`. Static assets are embedded with `embed`. The container is `FROM scratch` or `gcr.io/distroless/static`. No shell in the final image.
3. **No build step for the frontend.** htmx + hand-written vanilla JS + hand-written CSS. No npm, no bundler, no TypeScript, no framework. htmx is vendored as a single file in the repo.
4. **Offline.** The service must work with no network access. No CDN links, no font services, no external API calls, no telemetry. Fonts are system fonts.
5. **SQLite only.** `modernc.org/sqlite` (pure Go). One database file. No second datastore, no second container.
6. **Single admin.** One password from an environment variable. Session cookie. No user table, no registration, no roles.
7. **Raw logs are never mutated.** The uploaded file is stored byte-for-byte. Everything derived from it lives in the database or in sidecar index files and can be regenerated from the raw file.
8. **Privacy shapes are respected.** Logs arrive pre-scrubbed (`+*********65`, `j...@...`, `***.com`, `********-****-****-****-**********7c`). Never attempt to reconstruct, guess, or "clean up" scrubbed values.

## Stack

| Layer | Choice | Notes |
|---|---|---|
| Language | Go (latest stable at build time) | stdlib `net/http`; a small router is acceptable (`chi`) but not required |
| Templates | Go `html/template` | Server-rendered pages and htmx fragments |
| Interactivity | htmx 2.x (vendored) + vanilla JS modules | JS only where htmx cannot do it: upload, timeline canvas, log viewer |
| Storage | SQLite (WAL, FTS5) via `modernc.org/sqlite` | Migrations are numbered SQL files applied at startup |
| Files | Local filesystem under `DATA_DIR` | Raw uploads + binary sidecar indexes |
| Container | Multi-stage Dockerfile, distroless/static final stage | `docker compose up` must work with zero arguments beyond the env file |

Do not add a dependency without adding a one-line justification to `docs/DEPENDENCIES.md`.

## Repository layout

```
.
├── cmd/sift/main.go            entrypoint: config, migrate, start server
├── internal/
│   ├── config/                 env parsing, defaults, validation
│   ├── auth/                   password check, sessions, middleware, rate limit
│   ├── store/                  SQLite open, migrations, typed queries
│   ├── files/                  DATA_DIR layout, atomic writes, sidecar index I/O
│   ├── ingest/                 zip/gzip/text detection, extraction, dedup, job queue
│   ├── parse/                  banner splitter, section parsers, LOGGER/LOGCAT grammar
│   ├── analyze/                stack folding, signature normalization, rule engine, events
│   ├── web/                    handlers, templates, htmx fragments, JSON endpoints
│   └── web/static/             htmx.min.js, app.css, js/{upload,timeline,viewer}.js
├── migrations/                 0001_init.sql, 0002_….sql
├── testdata/                   mock logs and zips used by tests
├── docs/                       the five spec documents + DEPENDENCIES.md + DECISIONS.md
├── Dockerfile
├── docker-compose.yml
├── Makefile                    build, test, lint, run, image
└── README.md
```

Keep packages small and dependency direction one-way: `web → analyze → parse → store/files`. `parse` must not import `store`. `analyze` must not import `web`.

## Working rules

**Follow the task list.** `04-tasks.md` is ordered. Work one task at a time, in order, unless the owner reorders. Each task has acceptance criteria; a task is done when those criteria pass, not when the code compiles.

**Tests are part of the task.** The parser and analyzer are the heart of the product and are pure functions over text — they must have table-driven tests against `testdata/`. HTTP handlers get tests for auth, upload, and the JSON viewer endpoint. Do not ship a task in the parser/analyzer packages without tests.

**Use the mock as the oracle.** `testdata/debuglog-mock-5.24.7.txt` is a complete, correct sample. Every section parser must round-trip it. If the parser's output for the mock changes, a test must change with it and the change must be intentional.

**Prefer boring code.** Straightforward Go, explicit errors, no reflection-heavy frameworks, no clever generics. Someone reading this in two years with no context should follow it.

**Stream, don't slurp.** Log files are up to ~15 MB and the admin may drop 100 at once. Parsers read line by line with `bufio.Scanner` (buffer raised to 1 MB per line). Viewer endpoints read windows via the sidecar index, never the whole file. Never hold more than a bounded number of files in memory (`PARSE_WORKERS`, default 2).

**Migrations are append-only.** Never edit a migration that has been committed. Add a new one.

**Every write to `DATA_DIR` is atomic.** Write to a temp file in the same directory, fsync, rename.

**Log to stdout, structured, one line per event.** Use `log/slog`. Levels: debug/info/warn/error. No log files on disk.

**Errors reach the admin as sentences.** A failed parse shows "Could not parse LOGGER section: line 4021 did not match grammar" in the UI, not a stack trace and not "something went wrong".

**Do not invent scope.** No dark/light toggle, no i18n, no multi-user, no export, no iOS parser, no charts library, no websocket. If a task seems to need something not in the architecture doc, stop and ask.

## Definitions

- **Submission** — one uploaded report: a zip containing an optional user message and one log file. Also used loosely for the log inside it.
- **Section** — a banner-delimited block in the log prefix (SYSINFO, JOBS, …, LOGCAT). LOGGER is a section header whose body runs to end of file.
- **Line** — one physical line of the LOGGER or LOGCAT body.
- **Entry** — one logical log record: a line plus any continuation lines folded into it (stack-trace frames, wrapped text).
- **Signature** — the normalized form of an entry's message, used to group recurring entries across submissions.
- **Event** — a detected problem in a submission: crash, ANR, exception, error, blocked threads, or a hit on an admin-defined rule. Points at a line range and usually a signature.
- **Rule** — a data-driven detector (regex + scope + level/tag filters + severity). Built-in rules are rows flagged `builtin`, not code.
- **Sidecar index** — a binary file next to each raw log giving per-line byte offset, level, tag id, and entry id, enabling filtered random access without a database of lines.

## Commands

```
make build      # CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/sift ./cmd/sift
make test       # go test ./...
make lint       # go vet ./... && staticcheck ./... (if available)
make run        # go run ./cmd/sift with .env loaded
make image      # docker build -t sift:dev .
make size       # print binary size and image size — run after every task that adds a dependency
```

## Environment

| Variable | Default | Meaning |
|---|---|---|
| `SIFT_PORT` | `8080` | Listen port |
| `SIFT_DATA_DIR` | `/data` | Database + files |
| `SIFT_ADMIN_PASSWORD` | *(required)* | Plain password or `bcrypt:` prefixed hash |
| `SIFT_SESSION_TTL` | `720h` | Cookie lifetime |
| `SIFT_MAX_UPLOAD_MB` | `64` | Per-file upload cap |
| `SIFT_PARSE_WORKERS` | `2` | Concurrent parse jobs |
| `SIFT_LOG_LEVEL` | `info` | slog level |

The service refuses to start without `SIFT_ADMIN_PASSWORD` and says why.

## Decision log

Append to `docs/DECISIONS.md` whenever you make a choice the architecture doc leaves open. Format: date, decision, reason, alternatives rejected. Keep entries to three lines.

## When you are unsure

Stop and ask. A question costs a minute. A wrong assumption baked into the parser or the schema costs a rewrite.
