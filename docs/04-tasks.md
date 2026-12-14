# Sift — Build Plan

Ordered tasks for Claude Code. Work top to bottom. Each task lists what to build and the acceptance checks that make it done. Do not start a task until the previous one's checks pass. Check the boxes in this file as you go so progress is visible in the repo.

References: `02-agent-instructions.md` (rules), `03-system-architecture.md` (design, section numbers cited as §n), `05-design-spec.md` (UI).

---

## Tracks

v1.0.0 ships **both Android and iOS**. The work splits into two tracks worked in parallel by two people and their agents, against one shared foundation.

| Track | Owner | Scope |
|---|---|---|
| **Android** | coworker + agent | Phases 0–7 below. Signal-format Android logs. |
| **iOS** | owner + agent | Phase 2i and 5.3i. The iOS `Parser` implementation only. |
| **Shared** | whoever reaches it first | Everything else. Built once, reused by both. |

§18 is the rule that keeps this cheap: **iOS is one new package implementing `parse.Parser`, plus a `Detect` case, plus platform-scoped built-in rules.** The sidecar index, analyzer, normalizer, signatures, viewer, timeline, and analysis pages are platform-neutral and are never twinned — they see entries, not platforms.

### What is shared, and therefore never duplicated

`config` · `store` and migrations · `auth` · container · `files` and the sidecar index · ingest pipeline and worker pool · submissions list · upload UI · timeline · submission page · lines API · viewer · search · normalizer · signature writer · rescan · rules page · events/dismiss/mute · analysis page · settings.

A task in that list that appears to need iOS-specific behaviour means the platform abstraction has leaked. Stop and fix the seam, do not branch on platform in a shared layer. The only sanctioned exceptions are **display and filtering** — showing which platform a submission is, and filtering by it.

### The seam that makes both tracks possible

Three pieces of shared foundation must exist before either parser track gets far. They are called out in the tasks below and must not be retrofitted:

1. `parse.Parser` interface and `parse.Detect(r) (platform string, ok bool)` — task **2.0**.
2. `platform` column on `submissions` and on `rules` (default `android`) — in migration `0001`, task **0.3**. Migrations are append-only; getting this wrong costs a second migration forever.
3. Platform-neutral entry fields — section, level, tag, thread, ts, msg, stack. Anything an iOS log has that does not fit these is a design conversation, not a new column.

### iOS is blocked on inputs that do not exist yet

There is no iOS log format reference and no iOS mock file. Android has both (`docs/reference/signal-debuglog-anatomy.md`, `testdata/android/debuglog-mock-5.24.7.40.txt`), and the mock is the oracle every Android parser test asserts against. **The iOS track cannot start its parser tasks until the equivalents exist** — tasks **2i.0a** and **2i.0b**. Do not write an iOS grammar against a guessed format.

Conventions for every task:
- `make build && make test && make lint` pass.
- New dependencies are justified in `docs/DEPENDENCIES.md`.
- Open decisions go in `docs/DECISIONS.md`.
- `make size` after any task in phases 0, 1, 7.

---

## Phase 0 — Skeleton

### 0.1 Repository scaffold
- [x] `go mod init`, layout from `02-agent-instructions.md` §Repository layout, empty packages with doc comments.
- [x] `Makefile` with `build test lint run image size`.
- [x] `docs/` containing the five spec documents, `docs/reference/signal-debuglog-anatomy.md`, `docs/DEPENDENCIES.md`, `docs/DECISIONS.md`.
- [x] `testdata/android/debuglog-mock-5.24.7.40.gz` and `testdata/android/mock-submission.zip` (zip of the mock + a `message.txt`). The `.txt` mock, `testdata/ios/`, `.gitattributes`, `.gitignore` and `CLAUDE.md` are already in the repo — keep them.
- [x] Rename `Docs/` → `docs/` if it has not happened yet (`git mv Docs _d && git mv _d docs`; an open editor blocked it at review time). Go convention and every path in this contract are lowercase.
- [x] `README.md`: one paragraph, run instructions, env table.
- [x] `e2e/` browser harness (chromedp, `e2e` build tag, added 2026-09-02): `make e2e` drives the real UI headless against an in-process server; `make shot PAGE=… OUT=…` photographs a page of a running server. This is how an agent verifies UI without a person.

Acceptance: `make build` produces `bin/sift` that prints its version and exits 0 with `-version`.

### 0.2 Config
- [x] `internal/config`: parse env per §15 — every variable in the `02-agent-instructions.md` env table, including `SIFT_BIND`, `SIFT_COOKIE_SECURE`, `SIFT_APP_PACKAGE_PREFIX`, `SIFT_IOS_APP_PREFIX` — defaults, validation, `String()` with password redacted.
- [x] Startup refuses to run without `SIFT_ADMIN_PASSWORD` and prints one sentence.

Acceptance: table test covering defaults, overrides, invalid port, invalid duration, missing password.

### 0.3 Store and migrations
- [x] `internal/store`: open SQLite (`modernc.org/sqlite`) with pragmas from §3; two pools (1 writer, 4 readers).
- [x] Embedded migrations runner, `schema_migrations` table, `migrations/0001_init.sql` = full DDL from §9 including FTS5 table and sync triggers.
- [x] **Both tracks.** `0001_init.sql` includes `submissions.platform TEXT NOT NULL DEFAULT 'android'` and `rules.platform TEXT` (NULL = applies to every platform), both indexed where §9 indexes their siblings. §18 defers these to "when iOS is added"; iOS is in v1, so they land in the first migration. Migrations are append-only — omitting them here costs a second migration for the life of the project.
- [x] `store.Migrate` is idempotent.

Acceptance: test opens a temp DB, migrates twice, asserts every table in §9 exists and FTS5 is available (`SELECT fts5(?)` or insert/query round trip).

### 0.4 HTTP server, static assets, health
- [x] `cmd/sift/main.go` wiring: config → dirs → store → migrate → server → graceful shutdown on SIGTERM.
- [x] `internal/web`: router, `embed` of `static/` and `templates/`, `GET /healthz`, security headers from §11.
- [x] Vendor `htmx.min.js` (2.x) into `static/`.
- [x] Base template (`layout.html`) with nav per design spec, empty pages for `/`, `/analysis`, `/rules`, `/settings` behind auth stub.

Acceptance: `make run` serves `/healthz` → `200 ok`; `/static/htmx.min.js` served with correct content type; CSP header present.

### 0.5 Container
- [x] `Dockerfile` and `docker-compose.yml` from §16, `.env.example`.
- [x] `make image` builds; `make size` prints binary and image size.

Acceptance: `docker compose up` with `.env` containing only `SIFT_ADMIN_PASSWORD` serves `/healthz` on the configured port; image ≤ 20 MB; container runs as nonroot; `/data` is a volume.

---

## Phase 1 — Auth

### 1.1 Password and sessions
- [x] `internal/auth`: password check (plain or `bcrypt:` prefix, constant-time), session create/lookup/expire against `sessions` table, cookie per §11.
- [x] Login page, `POST /login`, `POST /logout`, middleware redirecting unauthenticated page requests to `/login?next=` and returning 401 for `/api/*`.
- [x] Rate limiter: 5 failures / 15 min / IP.

Acceptance: handler tests — wrong password 401 and rate-limited after 5; right password sets cookie; expired session rejected; `/healthz` and `/static/*` reachable without session; logout clears cookie and deletes row.

### 1.2 Viewer access: read without the admin password, add with it
*Created 2026-09-08 at the owner's request (SIF-74).*
- [x] A read-only viewer role beside the admin: `SIFT_VIEWER_ACCESS` = `admin` (default, everything behind the admin login), `open` (anyone reads; the admin signs in to change anything), `password` (viewers sign in with `SIFT_VIEWER_PASSWORD`). Sessions carry a role (migration 0005); every write, the Rules and Settings pages, the index rebuild and a delete confirmation need the admin's session.
- [x] A viewer's page renders no write control — no upload box, Delete, Retry, Rescan, Dismiss, Mute, Rules or Settings — and a Sign in link; a refused write answers 401/403 with a sentence or sends the page to the login form.

Acceptance: default mode unchanged (every existing test); open mode reads with no cookie and refuses every write; password mode opens the read pages to the viewer password and everything to the admin's; a viewer's page has no write control; e2e — a viewer sees the list without signing in, no Upload, signs in as the admin, sees Upload.

---

## Phase 2 — Ingestion and parsing

### 2.0 Platform dispatch seam
**Track: shared.** Both parser tracks build against this. It must exist before **2.2** — the zip extractor's member selection and the plain-text path both call `parse.Detect` — and must not be retrofitted afterwards.

- [x] `internal/parse`: the `Parser` interface from §18 — `Parse(r io.Reader, sink EntrySink) (*Report, error)`.
- [x] `parse.Detect(r io.Reader) (platform string, ok bool)`: sniffs the first lines of an extracted log and returns `"android"` or `"ios"`. Peeks through a `bufio.Reader` and rewinds — `Detect` must not consume bytes the parser then needs.
- [x] A registry mapping platform → `Parser`, so adding a platform is a registration, not a `switch` edited in five places.
- [x] `Report` holds prefix data in the generic shapes only (`kv`, `sections`, `threads`, `metrics`). Entry fields stay platform-neutral: section, level, tag, thread, ts, msg, stack.
- [x] An unrecognised log is rejected as a sentence — "This file does not look like an Android or iOS debug log." — not parsed on a guess.

Acceptance: `Detect` returns `android` for `testdata/android/debuglog-mock-5.24.7.40.txt` and `false` for a random text file; the byte stream after `Detect` is byte-identical to the input; a table test registers a stub parser under a fake platform and round-trips through the registry. No package outside `parse` names a concrete parser type.

### 2.1 Files layout and atomic writes
- [x] `internal/files`: `SubmissionDir(id)`, `WriteAtomic(path, r)`, `Remove(id)`, ULID generation.

Acceptance: test that a failed write leaves no partial file; rename semantics verified.

### 2.2 Container sniffing and extraction
- [x] `internal/ingest`: magic-byte detection (zip / gzip / text) per §5.2.
- [x] **Both tracks.** Container detection answers *what wrapper* only. Member selection and the plain-text path call `parse.Detect` (task 2.0) to decide whether a candidate is a log and for which platform; `ingest` never inspects the format itself. `ingest → parse` is the sanctioned direction; `parse` must not import `ingest`.
- [x] Zip extractor per §5.3 rules (content-based member selection, zip-slip guard, bomb guard, single-log rule, message member selection).
- [x] Gzip path and plain-text path.
- [x] Rejection reasons as sentences.

Acceptance: tests with `testdata/android/mock-submission.zip`, the `.gz`, the `.txt`, a zip with two logs (reject), a zip with a `../` path (reject), a zip with a 1-byte file that gunzips to 300 MB (reject).

### 2.3 Banner splitter
- [x] `internal/parse/sections.go`: streaming splitter per §6.2; emits `(title, body)` for prefix sections and hands the reader to the LOGGER body parser when the LOGGER banner is seen.

Acceptance: mock yields exactly 16 sections in the documented order with LOGGER last; a body line shaped like a banner without 3 preceding blank lines is not treated as a banner; a file with a banner width of 31 (different longest title) still splits.

### 2.4 Prefix section parsers
- [x] SYSINFO, JOBS (three subsections), CONSTRAINTS, CAPABILITIES (incl. fallback line), LOCAL METRICS (tree), FEATURE FLAGS (four subsections), PIN STATE, POWER (incl. `Date.toString()` history), NOTIFICATIONS (channels), KEY PREFERENCES, PERMISSIONS, TRACE, THREADS, BLOCKED THREADS (None and non-None).
- [x] Unknown title → raw only, no warning.
- [x] Per-line failures → `parse_warnings`, never abort.

Acceptance: table tests per section against the mock producing the exact expected structs (e.g. SYSINFO `App` → version `5.24.7`, code `927`; JOBS → 3 jobs, 2 constraints, 0 deps because `-- Dependencies` is `None`; LOCAL METRICS → 2 events, 6 splits; THREADS → **22** threads; POWER → 4 history rows with correct epoch ms). A malformed line in SYSINFO yields one warning and the rest of the section still parses.

### 2.5 LOGGER and LOGCAT line parsers
- [x] Regexes from §6.4 / §6.5 compiled once; parse functions return typed structs; `F` mapping; marker lines.
- [x] Fuzz tests for both line parsers and for the banner matcher (`go test -fuzz`, run ≥ 30 s locally once, seed corpus committed).

Acceptance: every LOGGER line in the mock parses; every LOGCAT line parses or is a marker; fuzzers find no panics.

### 2.6 Entry folding
- [x] `internal/parse/fold.go` implementing §6.6 as a streaming state machine.

Acceptance: the mock's `AttachmentDownloadJob` exception (five W lines: the prose line, the header `PushNetworkException: java.net.SocketTimeoutException: timeout`, three `\tat` frames) folds into **one** entry with `has_stack=true`, `exception_chain = [PushNetworkException, SocketTimeoutException]` — both names come from the single colon-chained header per §6.6; there is no `Caused by:` line — and `top_app_frame = …AttachmentDownloadJob.retrieveAttachment`; the following `JobRunner` line is a separate entry (different tag). Synthetic test: two exceptions back-to-back on the same thread fold into two entries, not one.

### 2.7 Time resolution and versions
- [x] §6.7 offset resolution; §6.8 per-entry version interning.

Acceptance: mock resolves to UTC offset −240 min (EDT) and `content_start`/`content_end` match the first/last LOGGER timestamps; LOGCAT `10-05 13:18:02.230` resolves to the same instant as LOGGER `2021-10-05 13:18:02.230 EDT`; a synthetic file with `Time` missing and zone `GMT+05:30` resolves to +330.

### 2.8 Sidecar index
- [x] `internal/files/index.go`: writer (streaming, from the entry callback) and reader (`Header()`, `Entries()` loaded, `Line(n)`, `Window(filter, offset, limit)`), format per §7.
- [x] Rebuild-on-demand when missing or magic mismatch.

Acceptance: round-trip on the mock: every entry's byte range read back from `log.txt` equals the original lines; `Window(levels=W)` on the mock returns the **3** W entries in order (the mock has 7 W *lines*; the exception's five fold into one entry, then the `JobRunner` and `SignalWebSocket` lines) — with `fold=0` the same window yields 7 lines; index size = 32 + 12·lines + 32·entries + tables.

### 2.9 Ingest pipeline and worker pool
- [x] `POST /submissions` multipart handler streaming to `tmp/`, dedup by sha256, insert `queued`, move files into place, enqueue.
- [x] Worker pool (`SIFT_PARSE_WORKERS`), status transitions, `parse_error` on failure, requeue on startup, retry endpoint.
- [x] Write `sections`, `kv`, `jobs`, `metrics`, `threads`, `power_history`, `parse_warnings`, denormalized `submissions` columns, `flags`.

Acceptance: uploading `mock-submission.zip` via `curl` results in a `ready` submission with correct SYSINFO columns and `line_count`; uploading it again returns the duplicate notice; killing the process mid-parse and restarting finishes the job; a corrupted file ends `failed` with a sentence and its raw file retained. Peak RSS during a 15 MB parse ≤ 40 MB (measure with a generated large file: repeat the mock's LOGGER body until 15 MB).

---

### 2.10 Duplicate logs are ignored and reported
*Created 2026-09-08 at the owner's request (SIF-71). Both platforms.*
- [x] `ingest` hashes every log member; a member whose hash matches a log already stored is skipped. All members duplicates → the upload is a duplicate of that submission, as today; some → a submission from the new members that records the skipped ones and where they live. *(§5.3 rewritten; a lone log seen inside an earlier report is a duplicate too; a copy inside one report is written once.)*
- [x] The upload row and the submission page say what was skipped, in a sentence, with a link.

Acceptance: the same file twice is a duplicate with a link (pinned); a zip whose members are all stored is a duplicate naming the earlier submission; a zip with one new and one stored member yields one submission with only the new member's lines, the notice names the skipped member, and the signatures' totals do not grow for it.

### 2.12 Android real log: the oracle, the format reference, and the App line
*Created 2026-09-08 at the owner's request (SIF-76): a real export from the owner's build, "do the same as we did for iOS". Android.*
- [x] `testdata/android/debuglog-mock-5.24.7.40.txt` replaces the 2021 hand-written mock: the owner's real log, every prefix section whole, the first 200 LOGCAT and 400 LOGGER lines, cut on entry boundaries, the app's and the company's names replaced by placeholders. `.gz` and `mock-submission.zip` alongside, the zip in the real layout (a folder stamped with colons, `DebugLogs.txt`, `Feedback.txt`).
- [x] `docs/reference/signal-debuglog-anatomy.md`, the Android counterpart of the iOS reference, from the log and the Signal-Android `v5.24.7` source.
- [x] Parser: the `App` line's multi-word label and four-part version; a LOGCAT line whose tag the scrubber ate keeps its own head; the sniff accepts only the format's section titles, so `Feedback.txt` is the message. Ingest: `Feedback.txt` shown as `reason — comment`; `__MACOSX/` members ignored; colons in member names ordinary; two concurrent uploads of one log settle as one submission and one duplicate.
- [x] `testdata/android/synthetic/prefix-rows.txt` carries the JOBS, FEATURE FLAGS and POWER rows the real export leaves empty, and a few stream lines naming the job, for the Jobs tab and the related-lines drawer; the five failure fixtures wear the new SYSINFO.
- [x] Every Android pin — parser, sidecar, analyzer, web, browser — moved to the new numbers, deliberately.

Acceptance: the oracle parses with no warning; the header card reads `samsung SM-G988B · Android 13 · Signal 5.24.7.40 (9309)`; 1 068 lines, 540 entries, 13 sections, six events with the "Job failed" one on line 935; the browser walks see the Samsung and the new lines; nothing in `testdata/`, the docs or the history names the app, the company or the package id. Human verification: the owner reads the reference against a line of their own log and uploads their real zip.

---

## Phase 2i — iOS ingestion and parsing

**Track: iOS.** Mirrors Phase 2's parser tasks for the iOS format. Everything Phase 2 built outside the grammar — files layout, container sniffing, the sidecar index, the ingest pipeline, the worker pool — is shared and is **not** rebuilt here.

`internal/parse/ios/` implements `parse.Parser`. It must not import `store`, must not import `web`, and must not be reachable except through the registry from 2.0.

### 2i.0a iOS log format reference
**Blocked on owner input.** Nothing else in this phase can start.

- [x] `docs/reference/ios-debuglog-anatomy.md`, written to the same depth as the Android one: section or block structure, line grammar with every field, timestamp format and zone handling, thread identification, crash and exception shapes, continuation/wrapping rules, and the scrubbing shapes iOS uses.
- [x] Every claim in it traced to a real log, not inferred from the Android format. The two are not variations of one grammar.
- [x] Anything genuinely undecidable from the samples is listed explicitly as an open question rather than guessed.

Acceptance: an agent can write the line grammar from this document alone, without opening a log file.

### 2i.0b iOS mock and fixtures
- [x] `testdata/ios/debuglog-mock-<version>.txt` — a complete, correct, scrubbed sample, the iOS counterpart of the Android mock and the oracle every iOS parser test asserts against.
- [x] The `.gz` and a `mock-submission.zip` alongside it, matching the Android fixture set.
- [x] Synthetic fixtures for the failure shapes: a crash, an unhandled exception, a hang or watchdog termination. *(Uncaught exception only: a native crash and a hang or watchdog kill leave nothing in an iOS log — anatomy §9, §11.8.)*

Acceptance: the mock is real output from a real device, scrubbed the way the app scrubs it — not hand-written to match a grammar we hope is right. `parse.Detect` returns `ios` for it.

### 2i.1 iOS structure splitter
Counterpart of 2.3.
- [x] Streaming splitter for whatever the iOS format uses to delimit its prefix blocks; emits `(title, body)` into the same generic `sections` shape. *(iOS has no prefix blocks; the per-launch metadata block is emitted as `LAUNCH`, `LAUNCH 2`, … — anatomy §2, §7.)*

Acceptance: the iOS mock yields its documented blocks in order; a body line that merely resembles a delimiter is not treated as one; the splitter streams (`bufio.Scanner`, 1 MB buffer) and never holds the file.

### 2i.2 iOS prefix parsers
Counterpart of 2.4.
- [x] Parsers for each iOS metadata block — device, OS, app version, build, and whatever else the format carries — into `kv`, `threads`, and `metrics`. *(iOS carries neither threads nor metrics — anatomy §2, §7; the launch block fills `kv`.)*
- [x] Unknown block → raw only, no warning. Per-line failure → `parse_warnings`, never abort.
- [x] The denormalized `submissions` columns (device, os, app version) populate identically to Android, so the submissions list and analysis pages need no iOS branch.

Acceptance: table tests per block against the iOS mock with exact expected structs, exact counts committed. A malformed line yields one warning and the rest of the block still parses.

### 2i.3 iOS line grammar
Counterpart of 2.5.
- [x] Regexes compiled once at package level; typed structs; level mapping onto the shared level set; marker lines. *(iOS has no marker lines — anatomy §3.)*
- [x] iOS levels map onto the same set the viewer and rules use. If iOS has a level Android does not, that is a design conversation before it is a code change. *(None: 💛🧡❤️ map onto I/W/E, 💚💙 onto D/V; nothing outside the set was observed.)*
- [x] Fuzz tests for the line parser and the block matcher, seed corpus committed.

Acceptance: every line in the iOS mock parses or is a marker; fuzzers find no panics.

### 2i.4 iOS crash and exception folding
Counterpart of 2.6.
- [x] Streaming state machine folding a line plus its continuations into one entry, producing `has_stack`, the exception chain, and the top app frame in the same fields Android fills.

Acceptance: a crash in the iOS mock folds into exactly one entry with the correct chain and top app frame; the following unrelated line is a separate entry; two back-to-back crashes fold into two entries, not one.

### 2i.5 iOS time resolution and versions
Counterpart of 2.7.
- [x] UTC offset resolution from whatever the iOS format provides; per-entry version interning. *(iOS timestamps are UTC: the offset is 0 and exact; the version at time of line comes from the latest launch block — anatomy §4, §7.)*

Acceptance: the iOS mock resolves to its true offset and `content_start` / `content_end` match its first and last timestamps; a fixture in a non-zero, non-DST zone resolves correctly; a fixture missing the zone falls back per the documented rule rather than assuming UTC.

### 2i.6 iOS end-to-end ingest
- [x] No new pipeline. Verify an iOS submission travels the **shared** 2.9 pipeline unchanged: upload → detect → parse → sidecar → rows. *(2i.6: iOS registered in `main` after Android; the ingest, web and e2e harnesses carry both platforms; nothing in `ingest`, `files` or `store` changed.)*

Acceptance: uploading the iOS `mock-submission.zip` yields a `ready` submission with `platform='ios'`, correct device/OS/version columns and `line_count`; the sidecar round-trips every entry's byte range; peak RSS for a 15 MB iOS log ≤ 40 MB. Any change needed in `ingest`, `files` or `store` to make this pass is a leak in the seam — fix it there and say so.

---

### 2i.7 Multi-log iOS zips
*Created 2026-09-08 at the owner's request (SIF-70).*
- [x] A platform declares `MultiLog` in its registration; `ingest` then keeps every log member in archive order and writes `log.txt` as their concatenation, each behind a `===== FILE: <member> =====` banner (`parse.FileBanner`). Android zips with two logs are still refused. *(§5.2 updated; `submission_logs` records each member.)*
- [x] The iOS parser reads a banner as a `FILE <member>` section and stamps the process (`main`, `NSE`, `SAE`) into each following entry's thread; the content span is earliest-to-latest; a member starts without a version until its own launch block.

Acceptance: a zip shaped like the real report becomes one ready submission whose sections list the files, whose Thread filter offers the processes, and whose line and entry counts are the members' sums; the one-log mock zip parses exactly as before; an Android zip with two logs is refused. Human verification: a real zip from the app.

### 2i.8 App frame for iOS stacks
*Created 2026-09-08 at the owner's request (SIF-73).*
- [x] With `SIFT_IOS_APP_PREFIX` unset or unmatched, `top_app_frame` is the first frame whose image is not a system image, before falling back to the first frame. *(Apple's dynamic libraries, dyld and the system frameworks are system images; the app executable under any name and the app's own frameworks count as the app.)*
- [x] The owner sets `SIFT_IOS_APP_PREFIX` to the app target's Product Name in the instance's `.env`; the value is never committed. *(Owner decision 2026-09-19, closed 2026-09-29: it stays unset until a real uncaught-exception log arrives — the first non-Apple frame already answers correctly.)*

Acceptance: the synthetic crash fixture's `top_app_frame` is `-[ConversationViewController updateNavigationTitle]` with the prefix unset and with the prefix `App`.

---

## Phase 3 — Submissions page and timeline

### 3.1 Submissions list
- [x] `GET /` page and `GET /submissions` fragment per design spec: filter bar (mode, range, **platform**, version, OS, device, severity, text search over user message + filename), paginated table with an OS column that reads `Android 11` / `iOS 15.1` (platform is visible without a separate column), per-row severity, counts, status badge, delete with confirm.
- [x] Text search uses `LIKE` on `user_message`/`original_name` (no FTS needed here).

Acceptance: handler tests for filters; empty state renders per design spec; a `failed` row shows the error and a retry button.

### 3.2 Upload UI
- [x] `upload.js`: dropzone + file picker, multi-file, batches of 5, per-file progress rows, result rows swapped in from the server fragment, list refresh via `HX-Trigger`.

Acceptance: dropping 20 files shows 20 rows updating independently; a rejected file shows its reason inline; the page never reloads.

### 3.3 Timeline API and canvas
- [x] `GET /api/timeline` per §12 (both modes, day/hour buckets, tz offset).
- [x] `timeline.js`: stacked bars by severity, hover tooltip, click/drag range select → filters list, wheel zoom, 7d/30d/90d/all, mode toggle, state in URL.

Acceptance: API test — a submission with `content_start` 23:30 and `content_end` 00:30 next day appears in two content-mode buckets and one upload-mode bucket; canvas renders with 0, 1, and 1 000 submissions without layout breakage; keyboard focusable with left/right moving the selection.

---

## Phase 4 — Submission page and viewer

### 4.1 Submission page shell
- [x] Header card (platform, device, OS, app version, uploaded, content span, counts, user message, flags), tabs: Log, Logcat, Events, Sections, Jobs, Metrics. The Logcat tab appears only when the submission has a LOGCAT stream (Android); tabs whose data the platform does not produce are absent, not empty.
- [x] Sections tab renders raw section text with `kv` shown as a table where available; Jobs tab renders `jobs` with constraints; Metrics tab renders the tree. *(Built from the design pass ahead of the parser; the acceptance below is checked once 2.3–2.9 produce a real submission.)*

Acceptance: renders the mock; the `trace_url` is shown as text, not a link (offline).

### 4.2 Lines API
- [x] `GET /api/submissions/{id}/lines` per §10 with all filters, `fold`, event ids per entry.

Acceptance: filtered offset semantics tested (offset counts matched entries); `fold=0` on a stack entry returns each frame as its own item; 200-entry window on a 15 MB file ≤ 30 ms.

### 4.3 Viewer
- [x] `viewer.js` per §13: virtualized list, level toggles, tag and thread filters, version filter, section tabs share the viewer, stack folding with expand, gutter events, `[`/`]` navigation, events side panel, thread hover names, copy raw lines.
- [x] Row rendering via `textContent` only; classes per design spec.

Acceptance: manual checklist in the PR description covering each interaction on the mock and on a generated 15 MB file; scrolling stays smooth (no more than ~300 DOM rows at any time); toggling `D` off changes `matched` and keeps the current top entry in view when possible.

### 4.4 In-file search and related lines
- [x] `GET /api/submissions/{id}/search` (plain/regex/case), `GET /api/submissions/{id}/related`, `GET /api/threads/{id}`.
- [x] Search box, match count with hidden-by-filter count, Enter/Shift+Enter cycling, highlight in visible rows; related-lines drawer opened from `JOB::` / `RecipientId::` buttons.

Acceptance: searching `JOB::b8e2c4d6` with `section=logger` in the mock returns **3** lines (file lines 379, 380, 385; the two further hits are in the JOBS prefix section, not the LOGGER stream); clicking that id in the viewer opens a drawer showing the JOBS row (AttachmentDownloadJob) plus its constraint row and the same 3 lines; regex `Job (failed|finished)` returns 2 matches; 15 MB search ≤ 150 ms.

---

### 4.5 Viewer and submission page for iOS
*Created 2026-09-08 at the owner's request (SIF-72).*
- [x] Thread column prints nothing for an empty thread; the Thread filter is offered only when the submission has threads. *(A named process is listed by its name alone; a real tid keeps "id name".)*
- [x] Jobs and Metrics tabs are absent for a platform that produces no jobs or metrics (iOS), present for Android even at 0. `LAUNCH` and `FILE` sections render like Android's. *(`?tab=jobs` on such a submission falls back to the log tab.)*

Acceptance: e2e — the iOS mock's page shows the tabs log, events, sections and no `[]` in the thread column; the Android mock's page is unchanged.

---

## Phase 5 — Analysis engine: signatures, rules, events

### 5.1 Normalizer
- [x] `internal/analyze/normalize.go` per §8.1 with the exception form.

Acceptance: table test — `Processing message with timestamp 1633456272103 from ********-****-****-****-**********7c` → `Processing message with timestamp <n> from <scrub>` (this is why §8.1 runs the integer step before the hex step); `Loaded 32 conversations in 87 ms` → `Loaded <n> conversations in <dur>`; the mock's exception entry → `exc: …PushNetworkException <- java.net.SocketTimeoutException @ …AttachmentDownloadJob.retrieveAttachment`; two different `JOB::` ids produce the same signature.

### 5.2 Signature writer
- [x] Replay entries from the sidecar; upsert `signatures`, `signature_occurrences`; maintain counts and first/last seen; FTS triggers verified.

Acceptance: mock produces the expected number of distinct LOGGER signatures (assert exact count once computed and commit it); uploading the mock twice under different hashes (edit one byte in SYSINFO) gives `file_count=2` for shared signatures; deleting a submission decrements counts.

### 5.3 Rule engine and built-ins
- [x] `internal/analyze/rules.go`: compile, evaluate per entry, threshold rules, section-scope rule (blocked threads), severity mapping for the exception rule.
- [x] Seed the nine built-in rules from §8.2 on first start, each written to `rules` with `platform='android'`. A rule whose regex is genuinely platform-neutral gets `platform=NULL`; do not mark one neutral to save a row.
- [x] **Both tracks.** Rule evaluation filters by `platform`: a submission is only ever matched against rules whose platform is its own or NULL. An Android rule must never fire on an iOS log.
- [x] Events written with line ranges, signature links, summaries; submission counters and `worst_severity`.

Acceptance: mock yields events — one `exception` (medium, W) on the AttachmentDownloadJob entry, one `rule` "Job failed" (low), zero crashes; `worst_severity=medium`. Synthetic fixtures in `testdata/`: a LOGCAT `FATAL EXCEPTION` block → one `crash` critical; an `ANR in` line → `anr`; a `BLOCKED THREADS` section with a trace → `blocked` high; 12 `Disconnected` lines → one threshold event; 9 → none.

### 5.3i iOS built-in rules
**Track: iOS.** Counterpart of 5.3. The engine itself is shared and is not rebuilt.

- [x] Built-in rules for the iOS failure shapes — crash, unhandled exception, hang/watchdog termination, and the iOS equivalents of the Android error and threshold rules — seeded with `platform='ios'`. *(§8.2 rows 10–15: uncaught exception, assertion failed, decryption failure, message processing failed, attachment download failed, websocket failure storm. No row for native crashes, hangs or watchdog kills: they leave nothing in the log (anatomy §9). Seeding now writes the built-ins that are missing by name, so existing installs get the rows.)*
- [x] Severity mapping consistent with Android, so `worst_severity` means the same thing on both platforms and the analysis page can rank them together. *(critical = crash class, high = exception with stack, medium = error lines and the app's own error signals, low = retried failures and storms — the same scale as rows 1–9.)*

Acceptance: the iOS mock yields its documented events with the right kinds and severities and zero Android rules firing; the synthetic iOS crash fixture yields one `crash` critical; loading an Android submission fires no iOS rule. Cross-check: with one Android and one iOS submission loaded, the analysis page's top-signature list contains both and neither is double-counted.

### 5.2i iOS scrub shapes in the normalizer
*Created 2026-09-08 at the owner's request (SIF-68).*
- [x] `xxxx-xx-xx-xxxHHH`, `…hhh`, `<hh…>`, `x.x.x.N`, `[ READACTED N...N ]` and `g…8Lc=` become tokens in `analyze.Normalize`, platform-neutral; Android tokens untouched. *(`<uuid>`, `<hex>`, `<data>`, `<dotted>`, `<token>`, `<key>`; §8.1 step 1.)*

Acceptance: the iOS mock's 36 "unexpected unparseable recipientId" lines are one signature with `total_count` 36; the Android oracle's signatures are unchanged; a table test per shape.

### 5.4 Rescan
- [x] `POST /rescan` and per-submission rescan on the worker pool; deletes and rebuilds events/occurrences; job status fragment with polling.

Acceptance: disable the "Job failed" rule, rescan, the event disappears; re-enable, rescan, it returns with a new id; counts on `signatures` unchanged after a rescan with no rule changes.

### 5.5 Rules page
- [x] CRUD per §10 with validation (regex compile errors shown inline), clone built-in, toggle, "Apply to existing submissions" button that triggers rescan.

Acceptance: creating a rule with an invalid regex shows the compiler message; built-in rows have no edit/delete controls; a cloned rule is editable.

### 5.6 Events tab, dismiss, mute
- [x] Events tab on the submission page (severity, kind, summary, line link, rule, dismiss with note, show-dismissed toggle).
- [x] Mute/unmute on signature rows and signature page; muted signatures hidden by default in top-lists and their events hidden by default in viewer gutter and events tab.

Acceptance: dismissing an event hides it from the gutter and the tab until "show dismissed"; muting the `Job failed` signature hides its event; both are reversible and nothing is deleted (row counts unchanged).

---

## Phase 6 — Analysis page

### 6.1 Aggregates
- [x] Queries from §14 with shared filter parameters; top signatures (by files / by total), top exceptions, top tags, version table, summary numbers.
- [x] Signature page with per-version and per-model breakdown and submission links to first line.

Acceptance: with the mock plus the synthetic fixtures loaded, numbers reconcile with `SELECT` checks in a test; page renders ≤ 300 ms with a generated dataset of 1 000 submissions × 200 signatures each (generator script in `testdata/gen/`, not committed output).

### 6.2 Filters and cross-links
- [x] Filter bar identical to the submissions page; clicking a version in the version table filters everything; clicking a signature opens its page; from the signature page, "open in viewer" lands on the first line with the search pre-filled.

Acceptance: URLs round-trip all filters; back button restores state.

---

## Phase 7 — Hardening and release

### 7.1 Performance verification
- [x] Measure and record in `docs/PERF.md`: parse time and peak RSS for 15 MB; viewer window latency; search latency; timeline with 1 000 submissions; analysis page; idle RSS after 10 minutes; image size. *(2026-09-08; every budget met; the image size waits for a machine that reaches the registries — the binary is 13.6 MB.)*

Acceptance: all within §17 budgets, or a documented decision explaining the miss.

### 7.2 Robustness
- [x] Startup with a corrupted `log.idx` rebuilds it; disk-full simulation leaves no partial files; SIGTERM during parse leaves the job `queued` and it resumes.
- [x] Fuzz corpora committed for line parsers and banner matcher.

### 7.3 Settings page and housekeeping
- [x] `/settings`: effective config (redacted), storage usage (DB size, files size, counts), version/build hash, "rescan all", "rebuild missing indexes".
- [x] Startup clears `tmp/`.

### 7.4 Accessibility and polish
- [x] Keyboard: all actions reachable; visible focus; viewer shortcuts documented in a `?` overlay. *(e2e walks Tab over every visible control on the list and the submission page and checks the ring; the list's row actions were unfocusable until hovered and are now in the tab order; the `?` overlay closed itself on the keystroke that opened it and now ignores it.)*
- [x] `prefers-reduced-motion` respected; contrast checked against design tokens. *(e2e emulates the preference and reads the computed transitions; `TestTokensMeetContrast` pins every text token at 4.5:1 and the focus ring at 3:1 from `design/tokens.css`.)*
- [x] Every error surface shows a sentence; no raw Go errors reach the UI. *(`TestErrorSurfacesAreSentences` reads the web sources: 88 call sites, each a sentence, none interpolating an error.)*

### 7.5 Docs and release
- [x] `README.md` complete: run with compose, env table, backup (copy `/data`), restore, delete, upgrade. *(7.5a, SIF-69.)*
- [x] `docs/DECISIONS.md` and `docs/DEPENDENCIES.md` up to date. *(Every decision of the iOS track and of 2026-09-08 recorded; no module added since e2e.)*
- [x] **Both tracks.** `v1.0.0` ships Android *and* iOS. Do not tag until Phase 2i and 5.3i are done and both parsers pass against their own mock. *(Phase 2i and 5.3i are merged; `make test` runs both parsers against their mocks on every change. Nine issues sit in Human Needed for the owner's verification; the tag waits for them.)*
- [x] `README.md` and `docs/reference/` cover both formats; the env table and run instructions are platform-agnostic. *(7.5a, SIF-69.)*
- [ ] Tag `v1.0.0`; `make image` reproducible. *(Prepared: the builder image is pinned to go.mod's Go minor, `make build` and `make image` stamp `git describe` into the binary, so the tag becomes the version on the Settings page. The tag itself and the image measurement are the owner's steps — SIF-39.)*

Acceptance: a fresh machine with Docker and the repo can be at a working login page within five minutes following only the README.

---

### 7.5a Docs for both platforms
*Created 2026-09-08 at the owner's request (SIF-69); split out of 7.5.*
- [x] README: a submission on each platform, the header card, the two mocks, the built-in rules per platform, backup/restore/delete/upgrade, the note that built-ins are seeded by name at start. `docs/reference/README.md` lists both references. The env table is platform-agnostic. `docs/DEPENDENCIES.md` current.

Acceptance: a reader of the README alone can upload either platform's mock and knows what to expect; nothing in the docs names the owner's app, company, bundle id or a person.

---

### 7.6 Tests for everything, a coverage gate, and the process rules
*Created 2026-09-08 at the owner's request (SIF-75).*
- [x] Measure cross-package coverage; test what no test reached: the binary's own boot (`cmd/sift`: both parsers, seeding, pipeline, HTTP, a clean stop), the migrations' shape, the store's index sweep, the small helpers behind the pages, the rule that reads continuations, the exception signature's frame fallback.
- [x] `make test` runs `scripts/coverage-gate.sh`: per-package floors that only go up; `make cover-gaps` lists the functions no test reaches.
- [x] Three rules in `CLAUDE.md`, `02-agent-instructions.md` and the Working Agreement: every piece of work is a Linear issue first; pull `main` before starting; every change ships with its tests, and merges happen only on a green `&&`-chained run.

Acceptance: `make test` prints per-package coverage and fails under a floor; no package under `cmd/` or `internal/` lacks a test file; the rules read the same in the three places.

---

## Phase 8 — v1 acceptance fixes

*Created 2026-09-19 at the owner's request: four agents screened the 17 Human Needed issues (UI/UX, performance and stress, functionality, product) and found 0 blockers, 15 Major, 42 Minor and 11 Cosmetic findings; "everything goes to Linear.. start addressing and fixing them". Each task is one Linear issue (SIF-77 … SIF-99) whose description holds the repro, the suspected cause and the acceptance; the finding ids (M1–M15, n1–n42, c1–c11, t1–t2) are the report's. The owner's decisions of 2026-09-19 are recorded in `docs/DECISIONS.md` by 8.9.*

### 8.1 Windows: every zip upload fails (M1 · SIF-77)
- [x] Release the extractor's hold on the upload before filing it; `Result.Close` is idempotent.

### 8.2 Test defects: keyboard e2e race, search budget query (t1, t2 · SIF-78)
- [x] The keyboard walk waits for the timeline and keys controls on stable attributes; the search budget test's plain and case-insensitive queries match.

### 8.3 Sign-in: open redirect through `next` (M2 · SIF-79)
- [x] `safeNext` accepts only a same-site path.

### 8.4 Auth and config: bcrypt viewer password, limiter note (n5, n42 · SIF-80)
- [x] A viewer password that verifies as the admin's is refused; the limiter's per-address bucket is documented.

### 8.5 Compose: `SIFT_PORT` in `.env` (M3 · SIF-81)
- [x] The container listens on 8080 whatever `.env` says; `SIFT_PORT` is the host port.

### 8.6 README: container operations that work as written (M4, n21, n22, n41 · SIF-82)
- [x] Backup, restore (ownership), upgrade, delete, bcrypt quoting, named volumes, TLS-proxy builds; an unwritable data directory fails with a sentence.

### 8.7 Rescans drop dismissals: warn where it happens (M5 · SIF-83)
- [x] Owner decision: warn and waive — a warning beside every rescan trigger, README and pitch reworded.

### 8.8 Fixtures keep infrastructure identifiers (M13 · SIF-84)
- [x] Owner decision: keep as is — recorded in DECISIONS.

### 8.9 Docs and decisions (n24, n25, n26, n38, c1 · SIF-85)
- [x] Docs drift fixed, the Build row stamped, pitch claims worded honestly, PERF.md numbers, the regex miss and the owner's 2026-09-19 decisions in DECISIONS.

### 8.10 Errors reach the admin as sentences (M12, n1 · SIF-86)
- [x] No raw Go error or server path in an upload row; one log line per rejected, duplicate or failed upload.

### 8.11 One malformed file can crash-loop the service (M14 · SIF-87)
- [x] Bounded per-entry text in both parsers; a submission interrupted repeatedly ends failed.

### 8.12 Ingest, parse and storage edge cases (n2, n3, n4, n20, n23, n35, n36, n37, n39, n40, c5, c11 · SIF-88)
- [x] Each edge case fixed with its test.

### 8.13 Viewer: level chips show their state (M7 · SIF-89)
- [x] The rule editor's chip rule no longer matches the viewer's chips.

### 8.14 Viewer: `]` steps over multi-line events (M8 · SIF-90)
- [x] `]` and `[` move between distinct events.

### 8.15 Viewer: Android thread filter (M9 · SIF-91)
- [x] The Thread option's value matches what the lines API filters on.

### 8.16 Viewer: the fold control is always visible (M10 · SIF-92)
- [x] "+N frames" is never clipped by the message.

### 8.17 Viewer: filters keep the reader's place (M11 · SIF-93)
- [x] A filter change keeps the top entry in view where possible.

### 8.18 Viewer: keyboard, focus, ARIA and copy (n7–n11, c8, c10 · SIF-94)
- [x] Roving tabindex, native-selection copy, all-levels-off, focus handling, ARIA, iOS time, no console error.

### 8.19 Events are windowed (M15, n34 · SIF-95)
- [x] The events panel and tab are paged; the lines API loads only the window's events.

### 8.20 Timeline: week buckets (M6 · SIF-96)
- [x] Owner decision: week buckets when the day columns don't fit; the newest bucket is always visible.

### 8.21 Timeline: selection and tooltip (n16, c7 · SIF-97)
- [x] Shift+arrow extends, a click selects the day, the tooltip waits 300 ms.

### 8.22 Pages and copy (n6, n12–n15, n17–n19, n27–n33, c2–c4, c6, c9 · SIF-98)
- [x] Each page and copy fix pinned by a test.

### 8.23 (post-v1) Prune signatures nothing references (SIF-99)
- [ ] Owner decision: after v1.0.0 — do not start before the tag.

### 8.24 Analysis page sits on §17's 300 ms budget (SIF-100)
- [x] The tags query runs alongside the rest of the page's queries; 184 ms p95 at 1 000 submissions.

Acceptance: every box above is ticked by its issue, and the same four-stage acceptance, run again on the result, finds no Major.

---

## Phase 9 — v1 acceptance round 2 fixes

*Created 2026-09-19 from acceptance round 2 on `main` @ `2b702c2` (report: the round-2 artifact linked from each issue): the four stages ran again on the Phase 8 result and found one Major and twenty-two Minor and Cosmetic findings (N1–N23). Each task is one Linear issue (SIF-101 … SIF-110) whose description holds the repro, the suspected cause and the acceptance. Worked from 2026-09-29 by the owner's agent at the owner's request; every issue closes with its tests and a green gated run.*

### 9.1 A graceful shutdown during a parse leaves the submission failed (N1 · SIF-101)
- [x] A cancelled worker context leaves the row `parsing` for the next start to requeue, the attempt still counted; the SIGTERM test parks after the parse.

### 9.2 The tail of an entry cut at 4 096 lines becomes a stray entry (N2, N3 · SIF-102)
- [x] The remainder of a cut entry continues the entry (level, time, thread) and raises no second event; an expanded huge entry renders through the viewer's windowing.

### 9.3 Signature pages headed "[" (N8 · SIF-103)
- [x] A heading is always recognisable: the exception class, else the first literal words after any leading placeholders, else the tag.

### 9.4 Timeline "All" hides the oldest reports (N10, N15 · SIF-104)
- [x] No report is silently absent from All (coarser buckets, or a note naming how many are not drawn); a multi-year axis carries the year.

### 9.5 README ops: restore on a fresh machine, a TLS build that stamps its version (N9, N11 · SIF-108)
- [x] `docker compose create` before the restore's copy, the volume named beside `down -v`, the Git Bash note; the TLS recipe passes `make build`'s `-X` flags; `dist/` and `sift-backup/` ignored.

### 9.6 Doc drift after the Phase 8 merges (N21 · SIF-105)
- [x] Phase 8 boxes ticked, 8.24 and this section added, the migration header and the 8.11 decision say 0007, PERF carries round 2's numbers and the events-paging figures, the regex figure is the measured one.

### 9.7 Viewer and page follow-ups (N4–N7 and round 1's partly fixed items · SIF-106)
- [x] Focus after "Show more events" and after a list row's *Keep*; the Sign in link carries `next`; drag-copy yields raw lines; a match inside a folded stack is revealed; the timeline's role and name; the seven contrast pairs; English 24-hour times on the timeline; controls reachable at 390 px, 768 px and 200 % zoom.

### 9.8 A line over 1 MB is served whole; native idle RSS near the budget (N12, N13 · SIF-107)
- [x] The lines API sends a cut line with the parser's marker and the viewer says so; the native idle figure measured and recorded.

### 9.9 The startup VACUUM blocks the service silently (N14 · SIF-109)
- [x] A log line before the reclaim, `/healthz` answering throughout, a size bound above which the operator runs it.

### 9.10 Copy and cosmetics (N16–N20, N22, N23 · SIF-110)
- [x] The empty-filter sentence, the truncated-zip sentence, thread names in the URL and in spec order, the pitch's rescan wording, the `time_unresolved` badge in words, the two refusal messages, neutral wording after an interrupted parse.

Acceptance: every box above is ticked by its issue with its tests, and the acceptance stages, run again on the result, find no Major.

---

## Phase 10 — after round 2: what the real log asked for

The owner's next batch (2026-09-29): the shapes the real Android oracle shows and three small follow-ups, each its own Linear issue. The header's app label (the owner's open question) is not here.

### 10.1 Built-in Android rules for the shapes the real log shows (SIF-111)
- [x] "Job lifespan exceeded", "Push registration failed" and "WebSocket reconnect churn" seeded like every built-in; the oracle's analysis carries the first two.

### 10.2 Filter the submissions list by the feedback reason (SIF-117)
- [x] `feedback_reason` stored on its own (migration 0008, backfilled from "reason — comment" messages) and a `reason=` select on the list; the filter bar wraps when its controls do not fit. The row keeps its "reason — comment" quote.

### 10.3 Learn the real names of obfuscated tags from stack frames (SIF-118)
- [x] `tag → source name` learned per parse (two- and three-character names only, clashes dropped) and shown beside the tag in the viewer, the related-lines drawer, the analysis rows, the tags panel and the signature page. Signatures stay keyed on the tag (DECISIONS 2026-09-30).

### 10.4 Keep Android system noise in LOGCAT out of the worst-severity badge (SIF-119)
- [x] An *Except messages* pattern on rules (migration 0010), in the editor and the Match column; the "Error line" built-in leaves Android's two known start-up messages alone, and built-ins take the release's definition at every start. A message list, not a tag list: ART logs the jdwp line under the app's own process name, as it logs an out-of-memory error.

### 10.5 Say in the header when a log spans an app update (SIF-120)
- [x] The versions a log's lines carry, recorded by the analysis pass in time order (migration 0011) so a rescan fills older reports; a "Spans an update" header row linking each newer version's first line, and the viewer's Version select filled from them.

### 10.6 `make lint` fails loudly when staticcheck is missing, and the code passes it (SIF-116)
- [x] No silent skip: `make lint` stops with the install command when staticcheck is missing, finds it where `go install` puts it, and checks the e2e code too; the install line in the README and docs/02; the unused code it found removed; ST1005 alone turned off in `staticcheck.conf`, with the reason.


### 10.7 The app name in the report header is a setting (SIF-121)
- [x] `SIFT_APP_NAME`, default `Signal`: in the header on both platforms, the README's Environment table with a how-to under it, `.env.example`, docs/02 and the Settings page.

## Phase 11 — the redesign

The owner's request (2026-09-30): redesign the whole UI — new, easy to control and to filter, usable by anyone in any situation, not a stock look; features found on the way are welcome; every view shown as a screenshot before the merge. The design spec's §0 is the new direction.

### 11.1 Redesign the whole UI: easier to control, easier to filter (SIF-123)
- [x] Three themes — Light, Dark, High contrast, or the system's — picked from the app bar, kept in the browser and applied before the first paint; every text colour passes 4.5:1 in each (`TestTokensMeetContrast`, per theme).
- [x] A command palette on every page (Ctrl+K, ⌘K, or the bar's "Search or jump to…"): the pages, the common actions, the themes, and as you type the reports and signatures that match (`GET /api/search`).
- [x] A facets panel beside the log: every level, tag, thread and version with how many entries choosing it would show — each dimension counted under every filter but its own (`GET /api/submissions/{id}/facets`); a click filters as the toolbar would, Clear resets, the panel remembers being hidden.
- [x] "Filtered by" chips above the list and the analysis page, one per filter with the link that drops it, and Clear all; the pill of a set filter is highlighted; a date window is named in the viewer's zone.
- [x] A shorter report header — crash, error and exception chips and the worst severity, the facts on one wrapping line — so the log keeps the screen; Copy link copies the view with its filters; the rescan warning sits under its button.
- [x] Phones: a tab bar, reports as cards, and a report page that scrolls with the log keeping a screenful; what scrolls into view clears the sticky bar.
- [x] `make gallery GALLERY=dir THEMES=light,dark,contrast` photographs every view, desktop and phone, for review.

### 11.14 Import debug logs from MinIO by date (SIF-136)
- [x] **Import from MinIO** on the admin's Submissions page: the last day, 7 or 30 days, or two dates. Sift runs `SIFT_MINIO_COMMAND` with `$SIFT_IMPORT_DIR`, `$SIFT_FROM`/`$SIFT_TO`, `$SIFT_FROM_DATE`/`$SIFT_TO_DATE` and `$SIFT_NEWER_THAN`/`$SIFT_OLDER_THAN`, then reads each file the command left as an upload: the same checks, duplicates skipped, at most 500 files. The command is split into words by Sift, with no shell, so it runs in the distroless image. It is shown in the panel and on Settings, with credentials masked, and documented in the README with an `mc cp` example and `MC_HOST_<alias>`. It is the one exception to the offline rule, accepted by the owners. `mc` is not installed on the owner's host, so it is untested here; the command contract is tested with the test binary and `cp` as fetchers.

### 11.13 New since your last look (SIF-135)
- [x] A reader with a name sees a dot on each report new to them: one they never opened (its name in bold), or one whose review someone else changed since they last opened it (a ring saying who). Their own reviews are not news. *New to you* in the filter bar counts them and lists only them (`?unseen=1`). Opening a report clears its mark. Built on 11.5's `report_views` and `reviews`, with no new table.

### 11.12 From a log line, see it across all reports (SIF-134)
- [x] The row menu (its button, or `h`) gains *See it across all reports*: the line's signature page, with every report that has lines like it, their versions and devices, and when it first appeared. The menu counts "in N reports · M lines". `GET /api/submissions/{id}/like` answers with the signature's id and counts, found by the `sigs.idx` key as a prefix of `signatures.hash`.

### 11.11 A Device tab for Android reports (SIF-133)
- [x] The owner's pick from the ideas offered after 11.3. The phone, Android and its build, the screen, the app build (version, commit, the servers the variant talks to, days installed), and what decides whether messages reach the phone. That covers Play Services and FCM, the background restriction, the app-standby bucket, registration, message notifications and their channel, the notification permission and the network when sent. Memory too. A warning marks what delays messages. It is read from the stored log's prefix sections when the tab first shows, so reports already on file have it. Anatomy §3.1.

### 11.7 Catch a wrong upload and say how to upload it right (SIF-129)
- [x] Every refusal names what the file was — a picture, a video, a PDF or Word file, a RAR/7z/tar archive, a password-protected zip, several reports packed together (zips or logs, by platform), the message without its log, `adb logcat` output, an empty file, a damaged `.gz` — and ends with the fix; the app's zip zipped again is simply read; a dropped folder is caught in the browser. The upload panel has *What to upload, and how*; the README a table of refusals and fixes.

### 11.6 Viewers review too, and sign in with their name (SIF-128)
- [x] The owner's answer to "should viewers review?": yes. A viewer's session may start, mark and reopen reviews (`POST /submissions/{id}/review` joins `POST /session/name`); everything else stays the admin's. With the viewer password the sign-in form needs a name; the admin's stays optional. In open mode, where a viewer has no password, *Add your name* in the top bar (or the sign-in form without a password) starts a named viewer session.

### 11.5 Who has seen and reviewed a report (SIF-127)
- [x] A name on each session (the sign-in form, the top bar; remembered by the browser for the next sign-in); opening a report records it (*seen by*); the admin starts a review, marks a report reviewed with a note, or reopens it, from a pill in the report's header or the palette; the list has a Review column and filter. A viewer is recorded and may rename itself, and may not review.

### 11.4 Hide lines like this one, from the row (SIF-126)
- [x] A button on every log row, and `h` on the cursor row, opens a menu with counts: *Hide N lines like this* (the same level, tag and message shape the analysis signs), *Hide N lines tagged T*, *Show only the N lines like this*. What is hidden shows as chips with counts and ×, in the Filters panel too, with an Undo; the address carries it; the count, search's "hidden by filters" and every facet respect it. The analysis pass writes `sigs.idx` beside `log.idx`; a report analysed before gets one built from its log on first use, never by a rescan.

### 11.3 A Device tab for iOS reports (SIF-125)
- [x] The phone by name (iPhone18,1 is the iPhone 17 Pro), iOS and its build, locale, country and language, the app's versions and each process's last full launch, the build's date and Xcode, the jailbreak check (a warning in the app's own words when it fails), the database size and the peak memory — read from the stored log when the tab first shows, so reports already on file have it. Anatomy §7.1.

### 11.2 Say what each page and tab is for (SIF-124)
- [x] One sentence under every page title; a "How it works" note that folds on the list, analysis, rules and settings pages (the Rules one says what a rule, an event and a severity are, built-in against custom, and what *Apply to existing submissions* does); one line at the top of the Events, Sections, Jobs and Metrics tabs and a tooltip on Log and Logcat. A viewer is told only about what it can use.

---

## Phase 12 — the owner's fixes after v1.0.0

The owner's notes (2026-10-07) after the v1.0.0 tag: each filter row can both show only one value and hide just that one value; every filter control opens from anywhere inside its border; a column header sorts its table, and a second click reverses it; the analysis tiles say what they count and lead to the reports and lines behind them. 12.1 comes first: without it the suite is red on the owner's Windows machine, and nothing merges on a red run.

### 12.1 Four tests fail on Windows only (SIF-139)
- [x] TestImportFromMinIO expects the mock's path with the platform's own separator. TestReclaimNowShrinksTheDatabase skips its read-only branch on Windows, which ignores a directory's read-only bit, and says so. TestOnlyTheImportStartsPrograms skips every dot-directory, including agent worktrees under `.claude/`. The e2e tests press Ctrl+K as a keyboard does (`ctrlKey`): chromedp's `KeyEvent` also sends a char event that slips past the page's `preventDefault`, so Windows typed a "k" into the palette. No product code changed.

### 12.2 Filters panel: Only and Hide on every row (SIF-140)
- [x] Every level, tag, thread and version row in the Filters panel has *Only* and *Hide* beside its count, two buttons next to the row's own: shown on hover and when the row has focus, always on touch screens and phones. A click on the row still does what it did. *Only* sets the levels to one, replaces the picked tags with one (showing it again if it was hidden), or picks the thread or version. *Hide* turns a level off, hides a tag as the row menu does (`xtags`), or hides a thread or a version, which is new: `xthreads=` and `xversions=` in the address and in the lines, search and facets APIs (`files.Filter.HideThreads`, `HideVersions`). An iOS process hides by its name, as `thread=` picks it. Several can be hidden at once. Each is a chip and a row in the Hidden list, with × and an Undo. Hiding the thread or version picked drops the pick, and picking a hidden one shows it again. Focus stays on the button pressed; when its row goes, focus moves to the row's way back.

### 12.3 Every filter control opens from anywhere inside its border (SIF-141)
- [x] A filter pill opens from anywhere inside its border: its caption, its padding and its chevron, not only its value. The native select is stretched over the whole pill, its padding the room the caption and chevron take and an equal negative margin giving that room back, so the pill keeps its width and the value its place; `controls.js`, loaded on every page by `shell.js`, measures the caption into `--pill-lead` and re-measures when a hidden pill shows or htmx swaps one in, and without it a pill works as before. The rule editor's full-width selects get the same. Of the rest, the segmented controls (upload/log date, 7d–All, by files/by occurrences) missed in their padding and between their buttons, a removable chip's × only answered on its 13px icon, and a search box's magnifier and padding did nothing: the buttons now share their control's padding, the × answers on its end of the chip, and a press anywhere in a search box puts the caret in it. A pill set in place on the list now shows the accent at once. The level chips, Add tag, the Filters panel's rows, the *Filtered by* chips, the review pill, the theme button, the tabs and the *Show muted* and *New to you* checkboxes already answered across their boxes. `e2e/hit_areas_test.go` asks the browser what a click at each corner, edge, caption, chevron and centre of every one of them lands on, at desktop and phone width.

### 12.4 Click a column header to sort; click again to reverse (SIF-142)
- [x] Every data table's header is a button: the first click sorts its column most to least — newest, longest, worst first; a name A to Z — the next click the other way round, and the sorted header carries `aria-sort` and an arrow. The submissions list, a signature's reports and the recurring problems sort in SQL from a fixed list of keys (`sort=<key>&dir=asc|desc`, left out for the default) with a tiebreak that keeps pages stable; versions compare by their numbers, and a value a row lacks sorts last both ways. The pager, the chips, the refresh, *Clear all* and the filter forms keep the sort; *by files* and *by occurrences* are two of the headers' sorts, and old `?sort=total` links still work. The tables whose rows are all on the page — Exceptions, Tags, By version, a signature's versions and devices, Rules, Jobs and Metrics — sort in the browser (`static/js/sort.js`), a metric's steps moving with it and Rules keeping its sort when the pane is drawn again. On a phone the list's headers are a row of sort pills.

### 12.5 The analysis tiles say what they count and open what is behind them (SIF-143)
- [x] Each of the analysis page's five tiles is one link, with an ⓘ beside its label (outside the link) whose note says in a sentence what the number counts and that the page's filters apply; it is shell.js's popover, opening on a click, a tap, Enter or Space and closing on Esc, a click elsewhere and as focus leaves it. *Submissions* opens the list under the same filter, the OS named with its platform and the device with its maker. *With crashes* and *Crashes* open `GET /analysis/events?kind=crash`, *Errors* and *Exceptions* the same page with `kind=error` and `kind=exception`: the analysis filter bar and chips, the way back keeping them, the three kinds as tabs, and every report with an event of the kind, newest first, twenty a page, each with its device, OS, app version and upload time, its count by kind, and under it its events — severity, kind and rule, the message and *Go to line N*, which opens the report on that line (in Logcat for a logcat event; a whole-section event says it has no line). Its totals are the tiles': both count every event of the kind, dismissed and muted ones too, which the list marks. An unknown kind lists the crashes.

### 12.6 An import reads as finished before its temporary folder is removed (SIF-144)
- [x] An import used to remove its temporary folder in a `defer` that ran after `finish` had marked it done. A reader who saw it finished could still find the folder, and `TestImportReadsWhatTheCommandFetched` failed about one run in five. Now the run's body returns its state and sentence, and `run` removes the folder before it finishes the run, on every path. `TestImportIsFinishedOnlyWithItsFolderGone` watches without sleeping and checks the folder the moment a run stops running.

---

## Phase 13 — after Phase 12

### 13.1 Mappings: upload a build's mapping and read its logs with the source's names (SIF-146)

The owner's request (2026-10-27): "build a new feature that enables uploading mapping files for a given version to de-obfuscate logs for android logs. Make it a new tab next to settings. When uploading a new mapping auto detect version that already exist that have no mapping for it if any. Then translate every log back to its original namings. Make it reactive where if new mapping is uploaded immediately fire up translation for available files and logs." Built in a cloud session that could not reach Linear; SIF-146 records it (2026-11-16).

- [x] A **Mappings** tab after Settings, the admin's alone. It lists every version the Android reports carry, with its mapping (file, classes, size, compiler, when and by whom) and how many of its reports the mapping has reached; the form starts on the newest version with no mapping, a chip picks another, and a file whose name carries a version picks that one (in the browser, and on the server when the field is left empty). A mapping is R8 or ProGuard `mapping.txt`, plain, gzipped or zipped, up to 1 GB unpacked; anything else is refused in a sentence. A new upload for a version replaces its mapping; *Delete* puts its reports back as written.
- [x] `internal/retrace` reads a mapping in one stream, keeping only the classes a log names, and translates stack frames (line ranges, inlined calls, overloads, R8's source-file comments, ProGuard's ranges), class names in messages and tags. The retrace writes `retrace.idx` beside `log.idx` (§8.7): the log is never changed. Each version's lines read with that version's mapping, LOGCAT and the prefix sections with the header's. Letters several classes share are named only where the entry's own lines settle which.
- [x] Reactive: a reconcile compares each ready Android report's mapping key with the one its sidecar was written under and queues what moved on the worker pool — when a mapping arrives or goes, when a report is parsed, when a retrace ends, and at start. The table polls while a retrace runs; the report's header says *Names from the mapping for …*, or why it could not be applied.
- [x] The viewer reads the mapped text and shows a mapped tag by its class's name; filters stay on the letters. **Names** (`n`, `names=raw`) shows the log as written. Search finds a line by either text; the related drawer and the Sections tab read mapped too. Events and signatures keep the log's names (DECISIONS, 2026-10-27).
- [x] Tests: the engine on R8 and ProGuard shapes; the sidecar round trip and damage; the store's mappings, retrace state and the mapping's tag names over the learned ones through a rescan; the oracle end to end with synthetic mappings for 5.24.7.37 and 5.24.7.40 (`testdata/android/synthetic/mapping-*.txt`): upload before and after the report, replace, delete, restart, a missing file; the page, its refusals and its admin-only access; the lines, search, related and sections reads; `e2e/mappings_test.go` in the browser; the gallery's 28–30.

### 13.2 iOS: one tab per log file when a report holds several (SIF-145)

The owner's request (2026-10-28): "in iOS … there is multiple files in the zip directory. So when I open the logs for iOS, it shows all the files in one place, which is very confusing. Can we like work something like making it as a tabs, and each tab is a separate file? … if there is only one file, do not show tabs." The screenshots went to the owner before the merge.

- [x] A report whose upload joined two or more logs has a tab per log above the viewer's toolbar. Each is named for what wrote it, read from the log's FILE section — *Main app*, *Notifications* (the notification service extension), *Share extension* — and when its first line was written, in the log's own zone: *Main app · Sep 4 09:12*, the owner's pick of four namings shown to them. Two tabs that would read alike show their seconds, then a number. The file's name and line count are its tooltip, and **All files** comes last. A log skipped as a copy has no tab, and a report of one log, or any Android report, has none at all. The page opens on `?file=N` (Log N, as the header numbers them), on every log for `?file=all`, on the log holding `?line=`, or else on the first. A jump to a line in another log (an event, a search hit, a link) opens that log's tab first. The address carries the tab, so Copy link keeps it, and the tabs are a tablist: the arrows, Home and End move along them.
- [x] Each tab is a log of its own. `file=N` on `/lines`, `/search`, `/facets`, `/like` and `/events/next` reads the entries that start on that log's lines alone (`files.Filter.FromLine`/`ToLine`, `Index.ScanLines`; the store's `EventFilter` line range, `EventTallyLines`). So the count, the search and its hits, the Filters panel, the row menu's counts, the docked Events panel and `]`/`[` are that log's (`]` and `[` wrap round within it), and the logs add up to All files. `/submissions/{id}/events/panel?file=N` without a cursor answers the whole panel, which the viewer draws again when a tab opens; the Events tab keeps the whole report's. Hides and filters carry across the tabs, and an N the report lacks reads every line.
- [x] Tests: the line scope in `files` (the window, the facets, `Locate`, the scan); the store's range in the tally, the pages and `NextEventLine`; the web over a joined three-log report (`TestOneTabPerLog`, `TestEventsPanelFollowsTheFileTab`) and the names (`TestFileTabNames`); `e2e/filetabs_test.go` with four logs in the browser; the gallery's 16e and 16f.

### 13.3 Release 1.2.0 (SIF-147)

The owner's request (2026-11-16): "once main is merged and pushed, bump the release: annotated tag `v1.2.0` on the new main HEAD, message 'Sift 1.2.0' plus a short list of what's new since v1.0.0 (Phase 12 fixes SIF-139..144, iOS one tab per log file SIF-145, Mappings) … Tag as me, not Claude."

- [x] 13.1 merges into main in the same command as a green `make build && make test && make lint && make e2e`.
- [x] An annotated tag `v1.2.0` on that merge, the owner as its tagger, its message *Sift 1.2.0* and what is new since v1.0.0: Phase 12 (SIF-139..144), iOS one tab per log file (SIF-145), Mappings (SIF-146). It is pushed to `origin`. The local-only `v1.1.0` a cloud session made was never pushed and is not a release.

### 13.4 Reports that hold only the tester's message (SIF-148)

The owner's request (2026-12-14), after an import from MinIO refused 253 files as "This zip holds the tester's message … but no log": "Having a report without logs is … actually designed in the upstream. So … we need to accept reports that has no logs, only user messages. But we also need to filter them … away from the … actual reports with full logs … the main thing is we need to accept them, not refuse them."

- [x] A zip whose only member is the tester's message is kept as a *message-only* report (§5.2): Android's `Feedback.txt` by its banner, iOS's `message_description_…txt` by its name; the app's zip zipped again too. Its status is `message`; it has its upload and its message and no `log.txt`, and is never queued, parsed, indexed, rescanned, retraced or counted by Analysis. A lone `notes.txt`, the app's message empty or not text, and a loose `Feedback.txt` are refused as before, with a sentence. It is a duplicate when its message member's path and text are (§5.3), so an import that fetches it again reads "already here" and two testers' same words stay two reports.
- [x] The list's *Kind* select — *reports with logs* (the default), *messages only (N)*, *reports and messages* — with its chip, shown once such a report is on file; *new to you* and the timeline follow the default; an empty list of reports with logs points to the messages. A message row names its file and shows a *message only* badge. Its page shows the file, the platform and the message with a notice, and has no tabs, poll, Download or Rescan; Delete works. Upload rows say "Message only, no log — Open"; the import's summary counts them.
- [x] Tests: `internal/ingest/message_test.go` (the fixtures `testdata/{android,ios}/message-only.zip` — the mocks' zips without their logs — zipped again, the refusals, the duplicate key, nothing claims or rescans it), `internal/store/messages_test.go` (the kinds, the filter count, *new to you*, the timeline), `internal/web/messages_test.go` (the receipt, JSON, the list, the chip, the empty state, the page, delete, the import summary), `e2e/messages_test.go` and the gallery's 31 and 32.

### 13.5 Release 1.3.0 (SIF-149)

The owner's request (2026-12-14), once 13.4 was pushed: "Merge and bump minor version".

- [x] 13.4 merges into main in the same command as a green `make build && make test && make lint && make e2e`.
- [x] An annotated tag `v1.3.0` on that merge, the owner as its tagger, its message *Sift 1.3.0* and what is new since v1.2.0: reports that hold only the tester's message (SIF-148). It is pushed to `origin`.

### 13.6 The image carries `mc` (SIF-150)

The owner's request (2026-12-14), after upgrading a deployment to 1.3.0: "the mc command is not in the image so it fails to fetch from minio it needs to be embedded in the image". Told that MinIO archived `mc` and that it takes the image past 20 MB, the owner chose to build it into the default image.

- [x] The Dockerfile's build stage builds `mc` at a pinned `MC_VERSION`, the pseudo-version of RELEASE.2025-08-13T08-35-41Z, in a layer before Sift's source. It is built inside its own module, where its go.sum vouches for its dependencies, so the build makes one sum.golang.org lookup instead of about 150. A `go install` build failed on the owner's machine when one of those lookups dropped. The final stage copies it to `/usr/bin/mc` and stays distroless and nonroot.
- [x] The README says the image carries `mc` and that upgrading means `make image`. It explains how to build `mc` to run Sift directly, and its TLS-proxy recipe builds and copies `mc` too. The budget, PERF.md (49,573,110 B), DEPENDENCIES and DECISIONS say so.
- [x] Tests: `TestTheImageCarriesMC` checks the pin, the build before the source, the final stage's copy, and that the README builds the same version. By hand: the Dockerfile's command builds `mc` in `golang:1.27-alpine`, `mc --version` runs in the image as nonroot, and an import from Sift in the container reaches `mc`, whose own error shows in the panel.

---

## Later (not in v1 — do not start)

- Startup-metrics trend chart from `metrics`.
- Compress `log.txt` at rest.
- Export events/signatures as CSV.
- Zip layout finalization once the owner provides the real structure — adjust `ingest` member selection and its tests.
