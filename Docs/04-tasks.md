# Sift — Build Plan

Ordered tasks for Claude Code. Work top to bottom. Each task lists what to build and the acceptance checks that make it done. Do not start a task until the previous one's checks pass. Check the boxes in this file as you go so progress is visible in the repo.

References: `02-agent-instructions.md` (rules), `03-system-architecture.md` (design, section numbers cited as §n), `05-design-spec.md` (UI).

Conventions for every task:
- `make build && make test && make lint` pass.
- New dependencies are justified in `docs/DEPENDENCIES.md`.
- Open decisions go in `docs/DECISIONS.md`.
- `make size` after any task in phases 0, 1, 7.

---

## Phase 0 — Skeleton

### 0.1 Repository scaffold
- [ ] `go mod init`, layout from `02-agent-instructions.md` §Repository layout, empty packages with doc comments.
- [ ] `Makefile` with `build test lint run image size`.
- [ ] `docs/` containing the five spec documents, `docs/reference/signal-debuglog-anatomy.md`, `docs/DEPENDENCIES.md`, `docs/DECISIONS.md`.
- [ ] `testdata/debuglog-mock-5.24.7.txt`, `testdata/debuglog-mock-5.24.7.gz`, and `testdata/mock-submission.zip` (zip of the mock + a `message.txt`).
- [ ] `README.md`: one paragraph, run instructions, env table.

Acceptance: `make build` produces `bin/sift` that prints its version and exits 0 with `-version`.

### 0.2 Config
- [ ] `internal/config`: parse env per §15, defaults, validation, `String()` with password redacted.
- [ ] Startup refuses to run without `SIFT_ADMIN_PASSWORD` and prints one sentence.

Acceptance: table test covering defaults, overrides, invalid port, invalid duration, missing password.

### 0.3 Store and migrations
- [ ] `internal/store`: open SQLite (`modernc.org/sqlite`) with pragmas from §3; two pools (1 writer, 4 readers).
- [ ] Embedded migrations runner, `schema_migrations` table, `migrations/0001_init.sql` = full DDL from §9 including FTS5 table and sync triggers.
- [ ] `store.Migrate` is idempotent.

Acceptance: test opens a temp DB, migrates twice, asserts every table in §9 exists and FTS5 is available (`SELECT fts5(?)` or insert/query round trip).

### 0.4 HTTP server, static assets, health
- [ ] `cmd/sift/main.go` wiring: config → dirs → store → migrate → server → graceful shutdown on SIGTERM.
- [ ] `internal/web`: router, `embed` of `static/` and `templates/`, `GET /healthz`, security headers from §11.
- [ ] Vendor `htmx.min.js` (2.x) into `static/`.
- [ ] Base template (`layout.html`) with nav per design spec, empty pages for `/`, `/analysis`, `/rules`, `/settings` behind auth stub.

Acceptance: `make run` serves `/healthz` → `200 ok`; `/static/htmx.min.js` served with correct content type; CSP header present.

### 0.5 Container
- [ ] `Dockerfile` and `docker-compose.yml` from §16, `.env.example`.
- [ ] `make image` builds; `make size` prints binary and image size.

Acceptance: `docker compose up` with `.env` containing only `SIFT_ADMIN_PASSWORD` serves `/healthz` on the configured port; image ≤ 20 MB; container runs as nonroot; `/data` is a volume.

---

## Phase 1 — Auth

### 1.1 Password and sessions
- [ ] `internal/auth`: password check (plain or `bcrypt:` prefix, constant-time), session create/lookup/expire against `sessions` table, cookie per §11.
- [ ] Login page, `POST /login`, `POST /logout`, middleware redirecting unauthenticated page requests to `/login?next=` and returning 401 for `/api/*`.
- [ ] Rate limiter: 5 failures / 15 min / IP.

Acceptance: handler tests — wrong password 401 and rate-limited after 5; right password sets cookie; expired session rejected; `/healthz` and `/static/*` reachable without session; logout clears cookie and deletes row.

---

## Phase 2 — Ingestion and parsing

### 2.1 Files layout and atomic writes
- [ ] `internal/files`: `SubmissionDir(id)`, `WriteAtomic(path, r)`, `Remove(id)`, ULID generation.

Acceptance: test that a failed write leaves no partial file; rename semantics verified.

### 2.2 Container sniffing and extraction
- [ ] `internal/ingest`: magic-byte detection (zip / gzip / text) per §5.2.
- [ ] Zip extractor per §5.3 rules (content-based member selection, zip-slip guard, bomb guard, single-log rule, message member selection).
- [ ] Gzip path and plain-text path.
- [ ] Rejection reasons as sentences.

Acceptance: tests with `testdata/mock-submission.zip`, the `.gz`, the `.txt`, a zip with two logs (reject), a zip with a `../` path (reject), a zip with a 1-byte file that gunzips to 300 MB (reject).

### 2.3 Banner splitter
- [ ] `internal/parse/sections.go`: streaming splitter per §6.2; emits `(title, body)` for prefix sections and hands the reader to the LOGGER body parser when the LOGGER banner is seen.

Acceptance: mock yields exactly 16 sections in the documented order with LOGGER last; a body line shaped like a banner without 3 preceding blank lines is not treated as a banner; a file with a banner width of 31 (different longest title) still splits.

### 2.4 Prefix section parsers
- [ ] SYSINFO, JOBS (three subsections), CONSTRAINTS, CAPABILITIES (incl. fallback line), LOCAL METRICS (tree), FEATURE FLAGS (four subsections), PIN STATE, POWER (incl. `Date.toString()` history), NOTIFICATIONS (channels), KEY PREFERENCES, PERMISSIONS, TRACE, THREADS, BLOCKED THREADS (None and non-None).
- [ ] Unknown title → raw only, no warning.
- [ ] Per-line failures → `parse_warnings`, never abort.

Acceptance: table tests per section against the mock producing the exact expected structs (e.g. SYSINFO `App` → version `5.24.7`, code `927`; JOBS → 3 jobs, 2 constraints, 0 deps; LOCAL METRICS → 2 events, 6 splits; THREADS → 21 threads; POWER → 4 history rows with correct epoch ms). A malformed line in SYSINFO yields one warning and the rest of the section still parses.

### 2.5 LOGGER and LOGCAT line parsers
- [ ] Regexes from §6.4 / §6.5 compiled once; parse functions return typed structs; `F` mapping; marker lines.
- [ ] Fuzz tests for both line parsers and for the banner matcher (`go test -fuzz`, run ≥ 30 s locally once, seed corpus committed).

Acceptance: every LOGGER line in the mock parses; every LOGCAT line parses or is a marker; fuzzers find no panics.

### 2.6 Entry folding
- [ ] `internal/parse/fold.go` implementing §6.6 as a streaming state machine.

Acceptance: the mock's `AttachmentDownloadJob` exception (lines "Experienced exception…" through the third `at` frame) folds into **one** entry with `has_stack=true`, `exception_chain = [PushNetworkException, SocketTimeoutException]`, `top_app_frame = …AttachmentDownloadJob.retrieveAttachment`; the following `JobRunner` line is a separate entry. Synthetic test: two exceptions back-to-back on the same thread fold into two entries, not one.

### 2.7 Time resolution and versions
- [ ] §6.7 offset resolution; §6.8 per-entry version interning.

Acceptance: mock resolves to UTC offset −240 min (EDT) and `content_start`/`content_end` match the first/last LOGGER timestamps; LOGCAT `10-05 13:18:02.230` resolves to the same instant as LOGGER `2021-10-05 13:18:02.230 EDT`; a synthetic file with `Time` missing and zone `GMT+05:30` resolves to +330.

### 2.8 Sidecar index
- [ ] `internal/files/index.go`: writer (streaming, from the entry callback) and reader (`Header()`, `Entries()` loaded, `Line(n)`, `Window(filter, offset, limit)`), format per §7.
- [ ] Rebuild-on-demand when missing or magic mismatch.

Acceptance: round-trip on the mock: every entry's byte range read back from `log.txt` equals the original lines; `Window(levels=W)` on the mock returns the 6 W entries in order; index size ≈ 12·lines + 24·entries + tables.

### 2.9 Ingest pipeline and worker pool
- [ ] `POST /submissions` multipart handler streaming to `tmp/`, dedup by sha256, insert `queued`, move files into place, enqueue.
- [ ] Worker pool (`SIFT_PARSE_WORKERS`), status transitions, `parse_error` on failure, requeue on startup, retry endpoint.
- [ ] Write `sections`, `kv`, `jobs`, `metrics`, `threads`, `power_history`, `parse_warnings`, denormalized `submissions` columns, `flags`.

Acceptance: uploading `mock-submission.zip` via `curl` results in a `ready` submission with correct SYSINFO columns and `line_count`; uploading it again returns the duplicate notice; killing the process mid-parse and restarting finishes the job; a corrupted file ends `failed` with a sentence and its raw file retained. Peak RSS during a 15 MB parse ≤ 40 MB (measure with a generated large file: repeat the mock's LOGGER body until 15 MB).

---

## Phase 3 — Submissions page and timeline

### 3.1 Submissions list
- [ ] `GET /` page and `GET /submissions` fragment per design spec: filter bar (mode, range, version, OS, device, severity, text search over user message + filename), paginated table, per-row severity, counts, status badge, delete with confirm.
- [ ] Text search uses `LIKE` on `user_message`/`original_name` (no FTS needed here).

Acceptance: handler tests for filters; empty state renders per design spec; a `failed` row shows the error and a retry button.

### 3.2 Upload UI
- [ ] `upload.js`: dropzone + file picker, multi-file, batches of 5, per-file progress rows, result rows swapped in from the server fragment, list refresh via `HX-Trigger`.

Acceptance: dropping 20 files shows 20 rows updating independently; a rejected file shows its reason inline; the page never reloads.

### 3.3 Timeline API and canvas
- [ ] `GET /api/timeline` per §12 (both modes, day/hour buckets, tz offset).
- [ ] `timeline.js`: stacked bars by severity, hover tooltip, click/drag range select → filters list, wheel zoom, 7d/30d/90d/all, mode toggle, state in URL.

Acceptance: API test — a submission with `content_start` 23:30 and `content_end` 00:30 next day appears in two content-mode buckets and one upload-mode bucket; canvas renders with 0, 1, and 1 000 submissions without layout breakage; keyboard focusable with left/right moving the selection.

---

## Phase 4 — Submission page and viewer

### 4.1 Submission page shell
- [ ] Header card (device, OS, app version, uploaded, content span, counts, user message, flags), tabs: Log, Logcat, Events, Sections, Jobs, Metrics.
- [ ] Sections tab renders raw section text with `kv` shown as a table where available; Jobs tab renders `jobs` with constraints; Metrics tab renders the tree.

Acceptance: renders the mock; the `trace_url` is shown as text, not a link (offline).

### 4.2 Lines API
- [ ] `GET /api/submissions/{id}/lines` per §10 with all filters, `fold`, event ids per entry.

Acceptance: filtered offset semantics tested (offset counts matched entries); `fold=0` on a stack entry returns each frame as its own item; 200-entry window on a 15 MB file ≤ 30 ms.

### 4.3 Viewer
- [ ] `viewer.js` per §13: virtualized list, level toggles, tag and thread filters, version filter, section tabs share the viewer, stack folding with expand, gutter events, `[`/`]` navigation, events side panel, thread hover names, copy raw lines.
- [ ] Row rendering via `textContent` only; classes per design spec.

Acceptance: manual checklist in the PR description covering each interaction on the mock and on a generated 15 MB file; scrolling stays smooth (no more than ~300 DOM rows at any time); toggling `D` off changes `matched` and keeps the current top entry in view when possible.

### 4.4 In-file search and related lines
- [ ] `GET /api/submissions/{id}/search` (plain/regex/case), `GET /api/submissions/{id}/related`, `GET /api/threads/{id}`.
- [ ] Search box, match count with hidden-by-filter count, Enter/Shift+Enter cycling, highlight in visible rows; related-lines drawer opened from `JOB::` / `RecipientId::` buttons.

Acceptance: searching `JOB::b8e2c4d6` in the mock returns 7 lines; clicking that id in the viewer opens a drawer showing the JOBS row (AttachmentDownloadJob, runAttempt 1) and the same 7 lines; regex `Job (failed|finished)` returns 2 matches; 15 MB search ≤ 150 ms.

---

## Phase 5 — Analysis engine: signatures, rules, events

### 5.1 Normalizer
- [ ] `internal/analyze/normalize.go` per §8.1 with the exception form.

Acceptance: table test — `Processing message with timestamp 1633456272103 from ********-****-****-****-**********7c` → `Processing message with timestamp <n> from <scrub>`; `Loaded 32 conversations in 87 ms` → `Loaded <n> conversations in <dur>`; the mock's exception entry → `exc: …PushNetworkException <- java.net.SocketTimeoutException @ …AttachmentDownloadJob.retrieveAttachment`; two different `JOB::` ids produce the same signature.

### 5.2 Signature writer
- [ ] Replay entries from the sidecar; upsert `signatures`, `signature_occurrences`; maintain counts and first/last seen; FTS triggers verified.

Acceptance: mock produces the expected number of distinct LOGGER signatures (assert exact count once computed and commit it); uploading the mock twice under different hashes (edit one byte in SYSINFO) gives `file_count=2` for shared signatures; deleting a submission decrements counts.

### 5.3 Rule engine and built-ins
- [ ] `internal/analyze/rules.go`: compile, evaluate per entry, threshold rules, section-scope rule (blocked threads), severity mapping for the exception rule.
- [ ] Seed the nine built-in rules from §8.2 on first start.
- [ ] Events written with line ranges, signature links, summaries; submission counters and `worst_severity`.

Acceptance: mock yields events — one `exception` (medium, W) on the AttachmentDownloadJob entry, one `rule` "Job failed" (low), zero crashes; `worst_severity=medium`. Synthetic fixtures in `testdata/`: a LOGCAT `FATAL EXCEPTION` block → one `crash` critical; an `ANR in` line → `anr`; a `BLOCKED THREADS` section with a trace → `blocked` high; 12 `Disconnected` lines → one threshold event; 9 → none.

### 5.4 Rescan
- [ ] `POST /rescan` and per-submission rescan on the worker pool; deletes and rebuilds events/occurrences; job status fragment with polling.

Acceptance: disable the "Job failed" rule, rescan, the event disappears; re-enable, rescan, it returns with a new id; counts on `signatures` unchanged after a rescan with no rule changes.

### 5.5 Rules page
- [ ] CRUD per §10 with validation (regex compile errors shown inline), clone built-in, toggle, "Apply to existing submissions" button that triggers rescan.

Acceptance: creating a rule with an invalid regex shows the compiler message; built-in rows have no edit/delete controls; a cloned rule is editable.

### 5.6 Events tab, dismiss, mute
- [ ] Events tab on the submission page (severity, kind, summary, line link, rule, dismiss with note, show-dismissed toggle).
- [ ] Mute/unmute on signature rows and signature page; muted signatures hidden by default in top-lists and their events hidden by default in viewer gutter and events tab.

Acceptance: dismissing an event hides it from the gutter and the tab until "show dismissed"; muting the `Job failed` signature hides its event; both are reversible and nothing is deleted (row counts unchanged).

---

## Phase 6 — Analysis page

### 6.1 Aggregates
- [ ] Queries from §14 with shared filter parameters; top signatures (by files / by total), top exceptions, top tags, version table, summary numbers.
- [ ] Signature page with per-version and per-model breakdown and submission links to first line.

Acceptance: with the mock plus the synthetic fixtures loaded, numbers reconcile with `SELECT` checks in a test; page renders ≤ 300 ms with a generated dataset of 1 000 submissions × 200 signatures each (generator script in `testdata/gen/`, not committed output).

### 6.2 Filters and cross-links
- [ ] Filter bar identical to the submissions page; clicking a version in the version table filters everything; clicking a signature opens its page; from the signature page, "open in viewer" lands on the first line with the search pre-filled.

Acceptance: URLs round-trip all filters; back button restores state.

---

## Phase 7 — Hardening and release

### 7.1 Performance verification
- [ ] Measure and record in `docs/PERF.md`: parse time and peak RSS for 15 MB; viewer window latency; search latency; timeline with 1 000 submissions; analysis page; idle RSS after 10 minutes; image size.

Acceptance: all within §17 budgets, or a documented decision explaining the miss.

### 7.2 Robustness
- [ ] Startup with a corrupted `log.idx` rebuilds it; disk-full simulation leaves no partial files; SIGTERM during parse leaves the job `queued` and it resumes.
- [ ] Fuzz corpora committed for line parsers and banner matcher.

### 7.3 Settings page and housekeeping
- [ ] `/settings`: effective config (redacted), storage usage (DB size, files size, counts), version/build hash, "rescan all", "rebuild missing indexes".
- [ ] Startup clears `tmp/`.

### 7.4 Accessibility and polish
- [ ] Keyboard: all actions reachable; visible focus; viewer shortcuts documented in a `?` overlay.
- [ ] `prefers-reduced-motion` respected; contrast checked against design tokens.
- [ ] Every error surface shows a sentence; no raw Go errors reach the UI.

### 7.5 Docs and release
- [ ] `README.md` complete: run with compose, env table, backup (copy `/data`), restore, delete, upgrade.
- [ ] `docs/DECISIONS.md` and `docs/DEPENDENCIES.md` up to date.
- [ ] Tag `v1.0.0`; `make image` reproducible.

Acceptance: a fresh machine with Docker and the repo can be at a working login page within five minutes following only the README.

---

## Later (not in v1 — do not start)

- iOS parser (§18).
- Startup-metrics trend chart from `metrics`.
- Compress `log.txt` at rest.
- Export events/signatures as CSV.
- Zip layout finalization once the owner provides the real structure — adjust `ingest` member selection and its tests.
