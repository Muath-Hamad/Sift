# Sift — Instructions for AI Agents

Read this file completely before touching the repository. It is the contract for how this project is built. When it conflicts with your defaults, this file wins. When it conflicts with the owner's explicit instruction in the current session, the owner wins.

## What you are building

Sift is a self-hosted, single-admin web service that ingests debug-log reports from a messaging app, parses them, detects crashes and errors, and lets the admin browse, search, and analyze them. v1 supports **both Android (Signal-format logs, exact grammar) and iOS**, through one platform-neutral pipeline: a per-platform `parse.Parser` behind a registry, and nothing downstream of `parse` aware of platform except display and filtering (§18). It ships as one container that exposes one configurable port and writes to one data directory.

The full design is in `03-system-architecture.md`. The ordered build plan is in `04-tasks.md`. The visual spec is in `05-design-spec.md`. The business framing is in `01-product-pitch.md`. Do not re-derive architecture that those documents already settle; if you believe a settled decision is wrong, say so and wait for the owner instead of silently diverging.

## Non-negotiable constraints

These are product requirements, not preferences.

1. **Footprint.** Target ≤ 30 MB idle RSS and ≤ 20 MB container image for Sift itself; the image also carries the pinned `mc` for Import from MinIO (about 31 MB, task 13.6), so it measures about 50 MB. Every dependency must justify itself. If a feature cannot be built within these limits, flag it rather than blow the budget.
2. **Single static binary.** Go, `CGO_ENABLED=0`. Static assets are embedded with `embed`. The container is `FROM scratch` or `gcr.io/distroless/static`. No shell in the final image.
3. **No build step for the frontend.** htmx + hand-written vanilla JS + hand-written CSS. No npm, no bundler, no TypeScript, no framework. htmx is vendored as a single file in the repo.
4. **Offline.** The service must work with no network access. No CDN links, no font services, no external API calls, no telemetry. Fonts are system fonts. One exception, accepted by the owner and the repository's owner on 2026-10-02 (task 11.14): the admin's **Import from MinIO** runs the command in `SIFT_MINIO_COMMAND`, which may reach the network. Sift's own code still dials nothing, the command runs only when the admin presses Import, and with the variable unset nothing leaves the machine. `os/exec` lives in `internal/ingest/import.go` alone (`TestOnlyTheImportStartsPrograms`).
5. **SQLite only.** `modernc.org/sqlite` (pure Go). One database file. No second datastore, no second container.
6. **Single admin, optional read-only viewers.** One admin password from an environment variable; the admin alone adds, changes and deletes. `SIFT_VIEWER_ACCESS` may open reading to viewers — anyone on the network (`open`) or whoever knows `SIFT_VIEWER_PASSWORD` (`password`) — who read everything and change nothing (task 1.2, SIF-74; README "Who can see what"). Session cookie that records which of the two it is. No user table, no registration, no roles beyond admin and viewer.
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
│   ├── parse/                  Parser interface, Detect, registry
│   │   ├── android/            banner splitter, section parsers, LOGGER/LOGCAT grammar
│   │   └── ios/                iOS block splitter, section parsers, line grammar
│   ├── retrace/                R8/ProGuard mapping reader, frame and class-name translation (task 13.1)
│   ├── analyze/                stack folding, signature normalization, rule engine, events
│   ├── web/                    handlers, templates, htmx fragments, JSON endpoints
│   └── web/static/             htmx.min.js, app.css, js/{upload,timeline,viewer}.js
├── migrations/                 0001_init.sql, 0002_….sql
├── testdata/android/           Android mock logs and zips used by tests
├── testdata/ios/               iOS mock logs and zips used by tests
├── docs/                       the five spec documents + reference/ + DEPENDENCIES.md + DECISIONS.md
├── .gitattributes              LF everywhere, testdata/ binary — the sidecar tests need byte-exact fixtures
├── Dockerfile
├── docker-compose.yml
├── Makefile                    build, test, lint, run, image
├── README.md
└── CLAUDE.md                   agent entry point: read this file first, then the queue in Linear
```

Keep packages small and dependency direction one-way: `web → {ingest, analyze} → parse`. `ingest`, `analyze` and `web` may import `store` and `files`. `parse` imports nothing else under `internal/`, and neither does `retrace`, which only `ingest` imports. `analyze` must not import `web`. The sidecar writer (`files`) is wired to the parser's entry callback by `ingest`; `parse` never sees it.

## Working rules

**Every piece of work is an issue first.** Nothing starts without a Linear issue that has a Scope and Acceptance. When the owner asks for something the board does not have, create the issue — Source: the owner's words and the date — then start it. No issue, no branch. *(Owner's rule, 2026-09-08.)*

**Pull before you start.** `git checkout main && git pull`, every time, before branching from the issue's `gitBranchName`. A branch from a stale main merges other people's work twice or silently undoes it. *(Owner's rule, 2026-09-08.)*

**Follow the task list.** `04-tasks.md` is ordered. Work one task at a time, in order, unless the owner reorders. Each task has acceptance criteria; a task is done when those criteria pass, not when the code compiles.

**Read the board.** The Linear columns are the state machine. *Backlog*: blocked by a predecessor, do not touch. *Todo*: unblocked; take it only when it is assigned to you or the owner said so. *In Progress*: an agent is on it. **Human Needed**: blocked on a person, for a decision, for an input only a human has (real logs, the zip layout), or for verification of finished work. *Done*. The moment your work needs a human, move the issue to *Human Needed* and write a comment saying exactly what you need and what you finished meanwhile; never wait silently in *In Progress*, and never start an issue that sits in *Human Needed*. Humans clear that column by answering in a comment and moving the issue back to *Todo* or *In Progress*, or to *Done* for a verification. The `needs-decision` and `human-verify` labels say which kind of attention an issue needs; the column says it needs it now.

**Tests are part of the task — for everything.** The parser and analyzer are the heart of the product and are pure functions over text — they must have table-driven tests against `testdata/`. HTTP handlers get tests for auth, upload, and the JSON viewer endpoint. Every change ships with its tests in the same commit: a new function, handler, template control, rule, migration or configuration variable gets a test that fails without it. `make test` measures coverage across the module and runs `scripts/coverage-gate.sh`; a package under its floor fails the build, and the floors are raised as tests land, never lowered. `make cover-gaps` lists the functions no test reaches. *(Owner's rule, 2026-09-08.)*

**Merge only on a green run.** Chain `make build && make test && make lint` (and `make e2e` when the UI changed) with `&&` in the same command as the merge, so a red suite stops it. Never pipe a suite through `grep` or `tail` inside that chain — a pipeline's exit code is the last command's, and that hid a red suite twice. Read the suite's own exit code, or write its output to a file and check the status first.

**Use the mock as the oracle.** `testdata/android/debuglog-mock-5.24.7.40.txt` is a complete, correct sample, and `testdata/ios/` holds its iOS counterpart once it exists. Every section parser must round-trip its own platform's mock. If a parser's output for a mock changes, a test must change with it and the change must be intentional. Neither mock is hand-written to match a grammar — both are real, scrubbed device output.

**Prefer boring code.** Straightforward Go, explicit errors, no reflection-heavy frameworks, no clever generics. Someone reading this in two years with no context should follow it.

**Stream, don't slurp.** Log files are up to ~15 MB and the admin may drop 100 at once. Parsers read line by line with `bufio.Scanner` (buffer raised to 1 MB per line). Viewer endpoints read windows via the sidecar index, never the whole file. Never hold more than a bounded number of files in memory (`PARSE_WORKERS`, default 2).

**Migrations are append-only.** Never edit a migration that has been committed. Add a new one.

**Every write to `DATA_DIR` is atomic.** Write to a temp file in the same directory, fsync, rename.

**Log to stdout, structured, one line per event.** Use `log/slog`. Levels: debug/info/warn/error. No log files on disk.

**Errors reach the admin as sentences.** A failed parse shows "Could not parse LOGGER section: line 4021 did not match grammar" in the UI, not a stack trace and not "something went wrong".

**Do not invent scope.** No dark/light toggle, no i18n, no multi-user, no export, no charts library, no websocket. If a task seems to need something not in the architecture doc, stop and ask.

**Two tracks, one foundation.** Android and iOS are built in parallel by two people and their agents; see `04-tasks.md` §Tracks for who owns what. The iOS parser is one package implementing `parse.Parser` — it is not a fork of the Android one and not a second pipeline. If iOS work appears to require a change in `files`, `store`, `ingest`, `analyze` or `web`, the platform seam has leaked: fix the seam and say so, rather than branching on platform in a shared layer.

**Never infer one platform's grammar from the other.** They are different formats that happen to describe similar things. The iOS grammar comes from `docs/reference/ios-debuglog-anatomy.md` and real sample logs, or it does not get written yet.

## Definitions

- **Submission** — one uploaded report: a zip containing an optional user message and one log file. Also used loosely for the log inside it. Carries a `platform` of `android` or `ios`, decided by `parse.Detect` after extraction. A *message-only* submission is a report the app's support form sent without a log: the zip holds the tester's message alone, its status is `message`, and nothing parses or analyses it (task 13.4).
- **Platform** — which app produced the log. Chooses the `Parser` and scopes which built-in rules may fire. Invisible to every layer below `parse` except for display and filtering.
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
make test       # go test -coverpkg=./internal/...,./cmd/... -coverprofile=cover.out ./... && scripts/coverage-gate.sh cover.out
make cover-gaps # the functions no test reaches
make lint       # go vet and staticcheck, the e2e tag included; fails when staticcheck is missing (go install honnef.co/go/tools/cmd/staticcheck@latest)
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
| `SIFT_VIEWER_ACCESS` | `admin` | Who may read (task 1.2): `admin`, `open`, or `password`; writes always need the admin's session |
| `SIFT_VIEWER_PASSWORD` | *(unset)* | The viewer password when `SIFT_VIEWER_ACCESS=password`; never the admin's |
| `SIFT_SESSION_TTL` | `720h` | Cookie lifetime |
| `SIFT_MAX_UPLOAD_MB` | `64` | Per-file upload cap |
| `SIFT_PARSE_WORKERS` | `2` | Concurrent parse jobs |
| `SIFT_LOG_LEVEL` | `info` | slog level |
| `SIFT_BIND` | `0.0.0.0` | Listen address |
| `SIFT_COOKIE_SECURE` | `false` | Set `Secure` on the session cookie (LAN over HTTP is the expected deployment) |
| `SIFT_APP_NAME` | `Signal` | The app's name in a report's header, before its version (task 10.7) |
| `SIFT_APP_PACKAGE_PREFIX` | `org.thoughtcrime.securesms` | Android: first stack frame under this prefix is `top_app_frame` |
| `SIFT_IOS_APP_PREFIX` | *(unset)* | iOS: same role, the app executable's name as it appears in stack frames; unset, the first frame outside Apple's images stands in (`docs/reference/ios-debuglog-anatomy.md` §11.11) |
| `SIFT_MINIO_COMMAND` | *(unset)* | The command that fetches debug logs from MinIO for the admin's import (task 11.14; README "Import from MinIO"); unset, there is no import |
| `SIFT_MINIO_TIMEOUT` | `10m` | How long one import's command may run before Sift stops it |

The service refuses to start without `SIFT_ADMIN_PASSWORD` and says why.

## Decision log

Append to `docs/DECISIONS.md` whenever you make a choice the architecture doc leaves open. Format: date, decision, reason, alternatives rejected. Keep entries to three lines.

## When you are unsure

Stop and ask. A question costs a minute. A wrong assumption baked into the parser or the schema costs a rewrite.
