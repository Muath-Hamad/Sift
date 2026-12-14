# Sift — System Architecture

Version 1.0 · Android (Signal 5.24.7 debug-log format) · single-admin · single container

This document is the source of truth for how Sift is built. `04-tasks.md` sequences the work; `05-design-spec.md` specifies the UI. Where this document is silent, decide, record the decision in `docs/DECISIONS.md`, and continue.

---

## 1. Goals and non-goals

**Goals**
- Ingest zipped debug-log reports in bulk, parse them fully, and store them permanently.
- Support Android and iOS reports through one platform-neutral pipeline (see §18); v1 ships both.
- Show a timeline of submissions by upload date and by log-content date, with severity density.
- Render any log in a logcat-style viewer with level/tag filters, in-file search, and jump-to-event.
- Detect crashes, ANRs, exceptions, errors, blocked threads, and admin-defined patterns automatically.
- Aggregate across submissions: recurring signatures, counts by version/OS/device.
- Let the admin mute signatures, dismiss events, and add/disable rules.
- Run as one static binary in one container, ≤ 30 MB idle RSS, ≤ 20 MB image for Sift plus the pinned `mc` the import runs (task 13.6), fully offline, but for the admin's import from MinIO (task 11.14), which runs a configured command.

**Non-goals (v1)**
- Multi-user. Export. Alerting. External integrations. Realtime push. Charts library. Light theme.

---

## 2. Component overview

```
┌──────────────────────────────── browser ────────────────────────────────┐
│  htmx-driven pages          upload.js        timeline.js      viewer.js  │
└──────────────┬───────────────────┬────────────────┬───────────────┬──────┘
               │ HTML/fragments    │ multipart      │ JSON          │ JSON
┌──────────────▼───────────────────▼────────────────▼───────────────▼──────┐
│ sift (Go, single process)                                                 │
│                                                                           │
│  web/        router · auth middleware · templates · fragment + JSON hdlrs │
│  ingest/     upload receiver · container sniffing · extraction · queue    │
│  parse/      banner splitter · section parsers · line grammars · folding  │
│  retrace/    R8/ProGuard mapping reader · frame and name translation      │
│  analyze/    normalizer · rule engine · event writer · rescan             │
│  files/      DATA_DIR layout · atomic writes · sidecar index r/w          │
│  store/      sqlite open · migrations · queries                           │
│                                                                           │
│  worker pool (N = SIFT_PARSE_WORKERS) ← job queue (in-process, durable    │
│  via submissions.parse_status)                                            │
└───────────────┬───────────────────────────────────┬───────────────────────┘
                │                                   │
        ┌───────▼────────┐                  ┌───────▼────────┐
        │  app.db        │                  │  files/<id>/   │
        │  SQLite WAL    │                  │  raw + index   │
        └────────────────┘                  └────────────────┘
```

Dependency direction: `web → {ingest, analyze} → parse`. `ingest`, `analyze` and `web` may import `store` and `files`; `parse` imports nothing else under `internal/` — it is pure: text in, structs out, no I/O of its own beyond an `io.Reader`. `retrace` (task 13.1, §8.7) is pure in the same way and `ingest` alone imports it: `ingest → retrace`. The sidecar writer lives in `files` and is wired to the parser's entry callback by `ingest`, so `parse` never knows the index exists.

---

## 3. Process model

**Startup**
1. Parse env → `config.Config`; fail fast with a sentence on any invalid value.
2. Ensure `DATA_DIR`, `DATA_DIR/files`, `DATA_DIR/tmp` exist.
3. Open SQLite with `_pragma=journal_mode(WAL)`, `busy_timeout(5000)`, `foreign_keys(ON)`, `synchronous(NORMAL)`. Single `*sql.DB`, `SetMaxOpenConns(1)` for writes is unnecessary with WAL but keep writes serialized through one connection to avoid `SQLITE_BUSY` churn: use two pools — one write conn (max 1), one read pool (max 4).
4. Apply migrations in order from embedded `migrations/*.sql`; record in `schema_migrations`.
5. Seed built-in rules if `rules` has no `builtin=1` rows (idempotent).
6. Requeue any submission with `parse_status IN ('queued','parsing')` (crash recovery).
7. Start worker pool. Start HTTP server. Then, with the listener up, reclaim free space in the database when a quarter of it (and at least 4 MB) is free pages and it is under 512 MB (`store.ReclaimSpace`, tasks 8.12 and 9.9): the log names the size before the VACUUM, reads go on through the read pool, writes wait; above the bound the log says so and `sift -reclaim` does it when the operator chooses. Handle SIGTERM: stop accepting, drain workers (≤ 30 s), interrupt a running reclaim, close DB.

**Worker pool.** Unbuffered channel of submission ids; N goroutines. Each job: `parsing` → parse → write sidecar → analyze → `ready`, or `failed` with `parse_error`. A job holds at most one file's parse state in memory; entries are streamed to the sidecar writer and to the analyzer, not accumulated.

**Memory discipline.** No in-memory cache of file contents. The viewer reads windows directly from disk via the sidecar. SQLite page cache default (2 MB). Target: idle ≈ 15–25 MB RSS, peak during 2 concurrent parses ≈ 60 MB.

---

## 4. Data directory

```
$DATA_DIR/
├── app.db                       SQLite (+ -wal, -shm)
├── tmp/                         upload staging; cleared at startup
└── files/
    └── <submission_id>/         id = 26-char ULID (sortable by time)
        ├── original.zip         byte-for-byte upload (or original.gz / original.txt if not zipped)
        ├── log.txt              decompressed log, byte-for-byte
        ├── message.txt          user message, if present in zip
        ├── log.idx              sidecar index (see §7)
        └── retrace.idx          what the log reads with its build's mapping (§8.7); only while one applies
└── mappings/
    └── <sha256>.txt             an Android build's mapping.txt, named by its hash (§8.7)
```

All writes: temp file in same directory → `fsync` → `rename`. Deleting a submission removes the DB rows (cascade) then the directory.

---

## 5. Ingestion

### 5.1 Upload

`POST /submissions` multipart, field `files[]`, repeated. Each part is streamed to `tmp/<ulid>` with a size cap (`SIFT_MAX_UPLOAD_MB`). The handler returns per-file results as an htmx fragment (name, status, submission id or error) — upload.js sends files in batches of 5 to keep progress granular and avoid one huge request.

### 5.2 Container detection

Detect by magic bytes, not extension:

| Bytes | Type | Action |
|---|---|---|
| `50 4B 03 04` | zip | extract members (§5.3) |
| `1F 8B` | gzip | decompress → treat as text |
| otherwise | text | handed to `parse.Detect` (§18); if no platform claims it, rejected with a sentence naming what it is — a picture, a video, a PDF, another kind of archive, `adb logcat` output, the feedback text alone, plain text — and ending with how to upload it right (task 11.7, `ingest/wrong.go`) |

Zip layout is to be finalized with the owner. The extractor is written against an interface `Extractor.Extract(r) (logReader, message string, err)` with these rules until told otherwise:
- Members are inspected by content, not name. The log member is the one for which `parse.Detect` returns `ok` (after gunzip if the member is gzip). `ingest` never inspects the format itself — that is the only way it stays platform-neutral.
- The message member is the largest remaining `.txt`/`.md`/no-extension text member under 64 KB. Absent → empty message. The Android export's `Feedback.txt` (anatomy §1) opens with a `======== FEEDBACK =========` banner, a `Reason:` line and a `Comment:` line; it is shown as `reason — comment` (`ingest.messageText`), and the Android sniff does not claim it as a log because its banner names no section the format defines.
- Nested zips are not followed, except one: a zip whose only content is one other zip — the app's zip zipped again — is copied beside the upload under the same size guard and read as the upload (task 11.7). Several zips inside a zip are several reports packed together, and are refused as such. A member marked encrypted makes a zip with no readable log a password-protected one. Directories are ignored. Members under `__MACOSX/` (the Finder's AppleDouble copies, one of them a `.txt`) are ignored. Zip-slip paths — `/`, `\`, a drive letter, a `..` component — are rejected; a colon elsewhere in a name is ordinary, the Android export's folder is stamped `…T12:44:20`.
- No log member, and the only other member is the tester's message (task 13.4) → a *message-only* report, which the app's support form sends when the tester attaches no log. The member is Android's when it opens with the `FEEDBACK` banner, iOS's when its name starts `message_description_` (the iOS message has no banner, so here alone a name decides; `docs/DECISIONS.md`). It is stored with its upload and its message, under status `message`, with no `log.txt`. A lone text member that is neither, or the app's message empty or not text, is refused with a sentence.
- More than one log member → for a platform whose registration says `MultiLog` (iOS: a report zips up to five), and only when every log member is that platform, all are kept in archive order and written into one `log.txt`, each behind a banner line `===== FILE: <member name> =====` (`parse.FileBanner`), with a newline added after a member that lacks one; the platform's parser reads the banner as a section and attributes what follows to the member. Any other case → reject, saying how many logs of which platform the zip holds ("several reports packed together") and to upload each report's zip on its own. A single log is never prefixed. Each member's name, hash, size and line range is recorded in `submission_logs` (task 2i.7).

### 5.3 Dedup

Every log is hashed as SHA-256 of its decompressed text — a lone upload as a whole, a report of several logs member by member — and `submission_logs` keeps the hashes. A log whose hash is already stored, on its own or inside an earlier report, is not stored again (task 2.10): a lone duplicate, or a report whose members are all stored, is rejected as a duplicate with a link to the submission that holds it; a report with some new members is stored from the new members only, and the skipped members are recorded with the submission that holds them (`duplicate_of`) and named on the upload row and the submission page. A member repeated inside one report is written once. The original zip of a rejected duplicate is discarded. A message-only report (§5.2) has no log to hash; it is hashed by its message member's path and text, which carry the report's UUID and stamp, so the same report fetched again is a duplicate and two testers who sent the same words are two reports (task 13.4).

### 5.4 Submission lifecycle

```
queued ──► parsing ──► ready
                 └───► failed (parse_error set; raw file retained; retry button)
```

`ready` submissions can be **rescanned** (analysis only, §8.4) without leaving `ready`.

A message-only report (§5.2, task 13.4) is inserted as `message` and stays there: it is never queued, parsed, indexed, rescanned or retraced, Analysis leaves it out because it reads only `ready` rows; the timeline and *new to you* leave it out by the list's default kind. The list shows it only when its *Kind* asks for messages.

---

## 6. Parser

Package `parse`. Input: `io.Reader` of the decompressed log. Output: a `Report` struct for the prefix plus a streamed sequence of `Entry` values for the LOGGER and LOGCAT bodies delivered to a callback. The parser never allocates a slice of all lines.

### 6.1 Format reference

The exact grammar is Signal Android 5.24.7 (`org.thoughtcrime.securesms.logsubmit`) as the owner's fork writes it. Full reference: `docs/reference/signal-debuglog-anatomy.md`. Mock: `testdata/android/debuglog-mock-5.24.7.40.txt` — the owner's real export cut short (every prefix section, 200 LOGCAT and 400 LOGGER lines) and scrubbed; the JOBS, FEATURE FLAGS and POWER rows it leaves empty are pinned on `testdata/android/synthetic/prefix-rows.txt`. Essentials reproduced here so this document is self-contained.

### 6.2 Banner splitting

Banner: `^={5,} (?P<title>.+?) ={5,}$` on a full line. Match only when the previous three lines are blank or the banner is at file start (defensive against look-alike lines inside bodies). Banner width is version-dependent — never hard-code it. Sections appear in a fixed order per app version, but the parser keys on **title**, not position; unknown titles are stored as raw sections.

Known titles in 5.24.7, in order: `SYSINFO`, `JOBS`, `CONSTRAINTS`, `CAPABILITIES`, `LOCAL METRICS`, `FEATURE FLAGS`, `PIN STATE`, `POWER` (API 28+ only), `NOTIFICATIONS`, `KEY PREFERENCES`, `PERMISSIONS`, `TRACE`, `THREADS`, `BLOCKED THREADS`, `LOGCAT`, `LOGGER`. The fork writes no `TRACE` (anatomy §2). `parse.Detect`'s Android sniff accepts a banner only with one of these titles, so the export's `FEEDBACK`-bannered message file is not a log; the splitter itself accepts any title, so a new section still lands in `sections`.

Once `LOGGER` is seen, banner matching stops; everything to EOF is LOGGER body.

Section text = lines between banner and next banner, with trailing blank lines trimmed (the format emits three).

### 6.3 Section parsers

| Section | Parse | Stored as |
|---|---|---|
| SYSINFO | `^(?P<k>[^:]+?)\s*:\s(?P<v>.*)$` per line | `kv` rows (section=`SYSINFO`) + denormalized columns on `submissions` |
| JOBS | subsections `-- Jobs`, `-- Constraints`, `-- Dependencies`; rows split on ` \| ` then `k: v` | `jobs`, `job_constraints`, `job_dependencies` |
| CONSTRAINTS | `k : bool` | `kv` |
| CAPABILITIES | subsections `-- Local`, `-- Global`; `k : v`; single-line fallback stored raw | `kv` (section=`CAPABILITIES/Local` etc.) |
| LOCAL METRICS | indentation tree: event (col 0) → `count/p50/p90/p99` (col 2) → split name (col 4) → `p50/p90/p99` (col 6) | `metrics` |
| FEATURE FLAGS | subsections `-- Memory`, `-- Current Disk`, `-- Pending Disk`, `-- Forced`; `k : v` | `kv` (section=`FEATURE FLAGS/Memory` …) |
| PIN STATE | `k: v` | `kv` |
| POWER | first 3 lines `k: v`; blank; history lines `^(?P<date>.+?): (?P<event>.*)$` with `Date.toString()` format `EEE MMM dd HH:mm:ss zzz yyyy` | `kv` + `power_history` |
| NOTIFICATIONS | 6 `k : v` rows then `-- channelId` blocks of `k : v` | `kv` (section=`NOTIFICATIONS/<channel>`) |
| KEY PREFERENCES | `k : v` | `kv` |
| PERMISSIONS | `^(?P<perm>\S+): (YES\|NO)$` | `kv` (value `YES`/`NO`) |
| TRACE | one URL or `<binary trace data>` | `submissions.trace_url` |
| THREADS | `^\[(?P<id>\d+)\] (?P<name>.*)$` | `threads` |
| BLOCKED THREADS | `None`, or `-- [id] name (BLOCKED)` + frames | `sections` raw + flag `blocked_threads_present` |
| LOGCAT | §6.5 | body stream (LOGCAT) |
| LOGGER | §6.4 | body stream (LOGGER) |

A subsection or section whose entire body is the single line `None` (seen in `JOBS/-- Dependencies` and `BLOCKED THREADS`) is empty: it yields zero rows and no warning.

Every section's raw text is also stored in `sections` regardless of structured parsing, so nothing is lost when a future app version changes a section's shape. A section parser that fails on a line records a `parse_warnings` entry (section, line, reason) and continues; it never aborts the submission.

Denormalized `submissions` columns from SYSINFO: `sysinfo_time` (epoch ms from `Time`), `manufacturer`, `model`, `product`, `os_version` (release only, e.g. `13` — the iOS parser fills the same column), `os_build`, `app_version` (e.g. `5.24.7.40` from `App`), `app_version_code` (`9309`), `build_variant`, `locale`, `days_installed`, `first_version`, `package`. Missing keys → NULL. The `App` line is `<label> <version> (<code>, <apk version>) (<git hash>) `; the label may hold spaces and the version four parts, so the version is the last token before the parenthesis (anatomy §3). POWER history rows are read as wall time in the log's offset (§6.7), not by their zone token.

### 6.4 LOGGER grammar

```
^\[(?P<ver>[^\]]+)\] \[(?P<thr>.{5})\] (?P<ts>\d{4}-\d\d-\d\d \d\d:\d\d:\d\d\.\d{3} \S+) (?P<lvl>[VDIWE]) (?P<tag>[^:]*): (?P<msg>.*)$
```

- `ver` — app version at write time; a file can contain several (the mock updates from `5.24.7.37` to `5.24.7.40` at L1017). Stored per entry as a small-int id into `versions` (interned per submission).
- `thr` — `main ` or a `%-5s` thread id. Trimmed; resolved against `threads` for display.
- `ts` — `yyyy-MM-dd HH:mm:ss.SSS zzz`. Stored as (a) the local wall-clock string, (b) `ts_ms`: epoch ms resolved using the SYSINFO anchor (§6.7).
- `lvl` — one of `V D I W E`.
- `tag` — ≤ 23 chars, interned into `tags`.
- `msg` — free text, already scrubbed.

Non-matching line → continuation of the previous entry: a message logged with newlines in it (the fork's update notice, an account dump — anatomy §6) writes its tail lines without a head, 27 of the mock's 400.

### 6.5 LOGCAT grammar

Signal does not control this section; it is `logcat -d` output, usually threadtime:

```
^(?P<md>\d\d-\d\d) (?P<time>\d\d:\d\d:\d\d\.\d{3}) +(?P<pid>\d+) +(?P<tid>\d+) (?P<lvl>[VDIWEF]) (?P<tag>.*?) *: (?P<msg>.*)$
```

- `--------- beginning of <buffer>` lines are entries with `kind=marker`.
- Year is absent: take from the SYSINFO anchor; if the resulting date is later than the anchor by more than a day, subtract one year (year rollover).
- `F` level (fatal) is accepted and mapped to `E` with `fatal=1`.
- Non-matching lines are continuations (native crash dumps, `chatty` collapses, arbitrary system output).
- A threadtime head with no `: ` after the level is a line whose tag the app's scrubber ate (`ViewRootImpl@1a2b3c[MainActivity]:` → `V...@...`, anatomy §4, §8): its first token is the tag and the rest the message, so it keeps its own time and level instead of continuing the entry before it. 56 of the mock's 200 LOGCAT lines; 2 more carry a scrubbed tag but a `: ` later in the message, and the ordinary grammar takes them (anatomy §4) — 58 scrubbed tags in all.
- Fallback section text `Failed to retrieve` → flag `logcat_missing`.

### 6.6 Entry folding

An **entry** is a line plus its continuations. Folding rules, applied in order while streaming:

1. A line that does not match the grammar → continuation of the current entry.
2. A matching LOGGER line whose `msg` starts with `\tat ` or `at ` or `Caused by: ` or `Suppressed: ` or `... N more` **and** has the same `thr` and `tag` as the current entry and `ts` within 2 s → continuation (stack frame).
3. A matching LOGGER line whose `msg` looks like an exception header (`^[\w.$]+(Exception|Error|Throwable)(: .*)?$`) **and** the current entry's message is a prose line (not itself a frame) with same `thr`/`tag`/≤ 2 s → continuation (the "exploded Throwable" pattern: prose line, then exception line, then frames).
4. Otherwise → new entry.

Each entry records: `line_start`, `line_end`, `first_level`, `tag`, `thread`, `ts_ms`, `has_stack` (≥ 1 frame folded), `exception_chain`, and `top_app_frame` (first frame whose package matches `SIFT_APP_PACKAGE_PREFIX`, default `org.thoughtcrime.securesms`; the iOS parser uses `SIFT_IOS_APP_PREFIX`).

`exception_chain` is the ordered list of exception class names, built from two sources: (a) an exception header line of the form `A: B: C: message` contributes every leading `[\w.$]+(Exception|Error|Throwable)` segment in order — the mock's `PushNetworkException: java.net.SocketTimeoutException: timeout` yields `[PushNetworkException, SocketTimeoutException]` from one line; (b) each `Caused by: X` continuation appends `X`. Class names are stored fully qualified; display may shorten them.

### 6.7 Time resolution

LOGGER timestamps carry an ambiguous zone abbreviation. Resolution:
1. Anchor = SYSINFO `Time` (epoch ms, submission time).
2. Take the **last** LOGGER entry's wall-clock string; assume it is ≤ 60 s before the anchor. Compute `offset = parse(last_ts as UTC) − anchor`, rounded to the nearest 15 minutes. That is the device's UTC offset at submission time, stored in `submissions.utc_offset_min` with the conventional sign — local = UTC + offset — so EDT is `−240`.
3. Apply `offset` to every LOGGER and LOGCAT timestamp in the file. DST changes within a 2-day file are accepted as a known inaccuracy of ≤ 1 h.
4. If SYSINFO `Time` is missing, use the abbreviation via Go's zone tables with `time.Parse` layout `MST`; if still ambiguous, treat as UTC and set flag `time_unresolved`.

`content_start`/`content_end` on `submissions` = min/max `ts_ms` over LOGGER entries.

### 6.8 Version handling

`submissions.app_version` = SYSINFO `App`. Per-entry version is stored in the sidecar (version id). Analysis filters "by app version" use per-entry version for event/signature counts and SYSINFO version for submission counts. The UI labels them "reported version" and "version at time of line" where both are shown.

---

## 7. Sidecar index (`log.idx`)

Purpose: random access into `log.txt` filtered by level/tag/kind, without storing lines in SQLite.

```
header (32 bytes)
  magic     "SIFTIDX\0"
  version   u16 = 1
  flags     u16
  lines     u32          number of line records
  entries   u32          number of entry records
  reserved  12 bytes

line records, `lines` × 12 bytes, in file order
  offset    u32   byte offset of line start in log.txt
  length    u32   byte length excluding \n
  entry     u32   index into entry records

entry records, `entries` × 32 bytes            (byte offset in the record on the right)
  line_start u32   0
  line_count u16   4
  section    u8    6    0=LOGGER 1=LOGCAT  (iOS has one body stream and uses 0 only)
  level      u8    7    0=V 1=D 2=I 3=W 4=E 5=marker
  tag_id     u16   8    index into tag table
  version_id u16   10   index into version table
  flags      u16   12   bit0 has_stack, bit1 fatal, bit2 continuation_only
  reserved   u16   14
  thread_id  u32   16   parsed thread id; 0xFFFFFFFF = main
  reserved   u32   20
  ts_ms      i64   24   resolved epoch ms (0 if unknown)
                        → 26 bytes of fields, padded to 32 so ts_ms is 8-byte aligned

tag table       u16 count, then count × (u8 len, bytes)
version table   u16 count, then count × (u8 len, bytes)
```

Size ≈ 12 B/line + 32 B/entry → ~2.2 MB for a 150 k-line file with ~120 k entries. Read with `os.File.ReadAt`; the entry table for a single file is small enough to load fully (≤ ~4 MB worst case) when the viewer opens a file, and is released when the request ends.

Filtered window query (viewer): scan entry records sequentially applying level/tag/section predicates, collect the k-th … k+n-th matching entries, then `ReadAt` their byte ranges from `log.txt`. Sequential scan of 120 k × 32 B is ~3.8 MB — well under 5 ms. No secondary index needed at v1 scale.

---

## 8. Analysis

Package `analyze`. Runs after parsing, consuming the entry stream a second time from the sidecar (so parse and analyze are independent and analyze can be rerun alone).

### 8.1 Signature normalization

`Normalize(msg string) string`, applied to the **first line** of an entry (frames excluded), in this order:

1. Scrubbed shapes → tokens: `\*{3,}[^\s]*` → `<scrub>`; `\S+\.\.\.@\.\.\.` → `<email>`; `\*\*\*\.[a-z]+` → `<domain>`; and the iOS scrubber's shapes (`docs/reference/ios-debuglog-anatomy.md` §8, task 5.2i): `xxxx-xx-xx-xxx[0-9A-Fa-f]{3}` → `<uuid>`, `…[A-Za-z0-9+/]{2,6}=+` → `<key>`, `…[0-9A-Fa-f]{3}` → `<hex>`, `<[0-9A-Fa-f]{2}…>` → `<data>`, `\bx\.x\.x\.\d+\b` → `<dotted>`, `\[ READACTED \d+\.\.\.\d+ \]` → `<token>`. They are literal strings no Android line carries by accident, so they are not gated on platform.
2. Prefixed ids: `JOB::[0-9a-f-]+` → `<job>`; `RecipientId::\d+` → `<recipient>`; `\[[0-9a-f-]{36}\]` → `<uuid>`.
3. Durations: `\b\d+ ?(ms|s|sec|m|min|h)\b` → `<dur>`.
4. Any integer or decimal: `\b\d+(\.\d+)?\b` → `<n>`. **This runs before the hex step** — otherwise a 13-digit epoch such as `1633456272103` matches `[0-9a-f]{6,}` and becomes `<hex>`, which is not what the 5.1 acceptance expects.
5. Hex blobs ≥ 6 that survived step 4 (so they contain at least one of `a–f`): `\b[0-9a-f]{6,}\b` → `<hex>`.
6. Collapse whitespace; trim; cap at 512 chars.

For entries with `exception_chain`, the signature is instead:
```
exc: <chain joined by ' <- '> @ <top_app_frame or first frame>
```
e.g. `exc: org.whispersystems.signalservice.api.push.exceptions.PushNetworkException <- java.net.SocketTimeoutException @ org.thoughtcrime.securesms.jobs.AttachmentDownloadJob.retrieveAttachment`

`signatures.hash` = SHA-1 of `level + "|" + tag + "|" + normalized`. Level and tag are part of identity so an `I` and a `W` with identical text are separate signatures.

Signatures are recorded for **every** LOGGER entry (all levels) — that is what powers "most recurring logs". LOGCAT entries are recorded too but flagged `section=1` and excluded from defaults.

Per submission, `signature_occurrences` stores count and first line. `signatures.total_count` / `file_count` are maintained incrementally and recomputed on rescan.

### 8.2 Event detection — built-in rules

Built-in rules are rows in `rules` with `builtin=1`, seeded at first start. They can be disabled but not deleted or edited (the admin clones one to customize).

| id | name | kind | scope | match | severity |
|---|---|---|---|---|---|
| 1 | Java crash | crash | both | tag `AndroidRuntime` and message contains `FATAL EXCEPTION`, or a LOGCAT entry with the `fatal` flag (level `F`, mapped to `E` per §6.5) | critical |
| 2 | Native crash | crash | logcat | message matches `^\*\*\* \*\*\* \*\*\*` or tag `DEBUG` with `signal \d+ \(SIG` | critical |
| 3 | ANR | anr | logcat | message contains `ANR in ` | critical |
| 4 | Blocked threads | blocked | section | `BLOCKED THREADS` ≠ `None` | high |
| 5 | Exception with stack | exception | logger | entry `has_stack` | high if level E, medium if W, low otherwise |
| 6 | Error line | error | both | level `E` and not `has_stack`, except the two messages Android writes at E in every healthy app: ART's `Not starting debugger since process cannot load the jdwp agent` and androidx.biometric's `Unable to cancel authentication. BiometricFragment not found` (`msg_exclude_regex`, task 10.4) | medium |
| 7 | Job failed | rule | logger | tag `JobRunner` and message matches `Job failed` | low |
| 8 | Job permanently failed | rule | logger | tag `JobRunner` and message matches `Job failed with a permanent` | medium |
| 9 | WebSocket disconnect storm | rule | logger | tag `SignalWebSocket` and message contains `Disconnected` — event only if ≥ 10 occurrences in the file (threshold rule) | low |
| 10 | Uncaught exception | crash | logger | iOS: tag `AppDelegate` and message starts `exception: ` — the `uncaughtExceptionHandler` report folded with its stack | critical |
| 11 | Assertion failed | rule | logger | iOS: level `E` and message starts `Assertion failed` (`owsFailDebug` in a release build) | medium |
| 12 | Decryption failure | rule | logger | iOS: tag `OWSMessageDecrypter` and message starts `Error while decrypting` | medium |
| 13 | Message processing failed | rule | logger | iOS: tag `MessageProcessor` or `OWSWebSocket` and message starts `Failed to process message` | low |
| 14 | Attachment download failed | rule | logger | iOS: tag `OWSAttachmentDownloads` and message starts `Attachment download failed` | low |
| 15 | WebSocket failure storm | rule | logger | iOS: tag `OWSWebSocket` and message starts `Websocket did fail` — event only if ≥ 10 occurrences in the file (threshold rule) | low |
| 16 | Job lifespan exceeded | rule | logger | tag `JobRunner` and message contains `Failing after surpassing its lifespan` — a job that gave up for good (task 10.1) | low |
| 17 | Push registration failed | rule | logger | message starts `GCM reregistration failed` — the tag is the job's obfuscated class, so the message alone (task 10.1) | medium |
| 18 | WebSocket reconnect churn | rule | logger | tag `IncomingMessageObserver` and message starts `Making websocket connection` — event only if ≥ 10 occurrences in the file (threshold rule; task 10.1) | low |

Rows 1–4, 7–9 and 16–18 carry `platform='android'`; rows 10–15 carry `platform='ios'` (task 5.3i, shapes from `docs/reference/ios-debuglog-anatomy.md` §9–10 and the 5.21.0.54 source); rows 5 and 6 are platform-neutral and reach both. iOS has no row for native crashes, hangs or watchdog kills, which leave nothing in the log, and an iOS crash entry also satisfies row 5, so it is reported once as a crash and once as an exception (§8.3). Seeding writes whichever built-ins are missing by name and brings those already there to the release's definition, leaving on or off as the admin set it, so a release that adds or changes rows reaches an existing install at its next start (task 10.4); the log names a changed built-in, and *Rescan all* applies it to the reports on file.

Each event stores `line_start`, `line_end` (entry range), `signature_id`, `rule_id`, `severity`, `summary` (first 200 chars of the message), and `ts_ms`.

Submission counters: `crash_count` (kinds crash+anr), `error_count` (kind error), `exception_count` (kind exception). `worst_severity` drives timeline color.

### 8.3 Rule engine semantics

```
rule
  kind        crash | anr | blocked | exception | error | rule
  scope       logger | logcat | both | section
  level_in    subset of V D I W E (empty = any)
  tag_regex   optional, anchored
  msg_regex   optional, RE2 syntax, unanchored
  msg_exclude_regex  optional, RE2 syntax, unanchored: an entry whose message matches never fires the rule (task 10.4)
  has_stack   null | true | false
  min_count   default 1; threshold rules emit one event referencing the first occurrence
  severity    critical | high | medium | low
  enabled     bool
  builtin     bool
```

Rules compile at load and on change; an invalid regex is rejected at save time with the compiler's message. Evaluation is per entry: all enabled rules whose scope includes the entry's section and whose predicates all pass emit an event. One entry can produce multiple events (e.g. exception + job failed). Rule matching uses the entry's first line for `msg_regex` and `msg_exclude_regex` unless `match_continuations=true`, in which case the folded text is used; a section rule tests both against the section's body.

### 8.4 Rescan

`POST /rescan` (all) or `POST /submissions/{id}/rescan`. Deletes events, signature occurrences and learned tag names (§8.6) for the affected submissions, replays entries from the sidecar through analysis, recomputes counters and the app versions the log's lines carry (`submissions.versions`, task 10.5). Runs on the worker pool. Triggered manually from the Rules page after changes ("Apply to existing submissions") — never automatic, so editing rules stays instant.

### 8.5 Mute / dismiss model

- **Mute a signature** (`signatures.muted=1`): the signature stays counted but is hidden from top-lists by default, and events pointing at it are hidden by default. Reversible.
- **Dismiss an event** (`events.dismissed=1`, optional note): hides that one event. Reversible.
- **Disable a rule**: stops producing events on future parses/rescans; existing events remain until rescan.

"Show muted/dismissed" toggles exist on every list. Nothing is ever deleted by these actions.

### 8.6 Learned tag names

An obfuscated Android build gives its classes names of a letter or two, and a class logs under its simple name, so LOGGER tags read `g7`, `o5`, `p`. A stack frame keeps the source file: `at x3.g7.u(UpdateApkJob.java:3)` says the class `x3.g7` was compiled from `UpdateApkJob.java`. The analysis pass records, per submission, `tag → name` in `tag_names` (migration 0009) for every tag the log carries whose frames name it, under these rules (task 10.3):

- only names of two or three characters, a letter then letters or digits: the build names classes package by package and reuses single letters in every package (the Android oracle's `p` is BaseJob in its frames and another class where it logs `onOpen()`);
- only a source file that reads as a class name, never `SourceFile`;
- a name whose frames give two files or two packages is left out.

The name is shown beside the tag, never instead of it: the viewer's tag cell reads `g7 (UpdateApkJob)` (the lines API's `tagName`), and the analysis page's rows, tags panel and signature page carry it when **every** submission under the filter that holds the row learned the same name — the letters change with every build. It is not part of a signature: whether a log happens to hold the revealing frame must not split one problem into two. Deobfuscating exactly needs the build's `mapping.txt`, which §8.7 adds: a name a mapping gives a tag wins over a learned one wherever names are read (the view `tag_names_all`), and a rescan, which relearns `tag_names`, leaves it alone.

### 8.7 Mappings and the retrace

An Android release build renames classes and methods (`x3.g7.u`), and its R8 or ProGuard `mapping.txt` says what each was called in the source. The admin uploads one per app version on the **Mappings** page (task 13.1; §10); the version is the one LOGGER lines start with. The file is stored as `mappings/<sha256>.txt` (a hash, never the typed version, names it) and a `mappings` row says which version it is for; a new upload for a version replaces it, and a file no version names any more is removed. A mapping may arrive plain, gzipped or zipped, up to 1 GB unpacked (`ingest.MaxMappingBytes`, not `SIFT_MAX_UPLOAD_MB`: a large app's mapping outgrows a log's cap).

Reports are read with it through a sidecar, `retrace.idx` beside `log.idx` — the raw log is never touched (constraint 7). The sidecar holds only what changed: the text of each body line whose frames or class names the mapping translates; for each version, the tags whose letters the mapping gives one name; per entry, the tag of an entry whose letters several classes share, settled by the classes that entry's own lines mention (the oracle's `p` is BaseJob on the entry whose frames run through `x3.p`, and another class where it logs `onOpen()`, where it stays `p`); and the prefix sections whose bodies changed. A frame becomes the source's (`at org…UpdateApkJob.onRun(UpdateApkJob.java:113)`), an inlined call keeps the line's place and names the frames it was folded into (`… ← inlined into org….BaseJob.run(BaseJob.java:61)`), and a method two overloads share with no line to choose reads `stop|halt`. Each line is read with its own version's mapping; a LOGCAT line and the prefix, which carry none, with the header's.

**Reactive, and durable without a queue table.** A report's key is each version it carries (`submissions.versions`, else the header's) that has a mapping, with that mapping's hash; `retraces.mapping_key` is the key its sidecar was written under. A reconcile compares the two and queues every report whose key moved on the worker pool (`SIFT_PARSE_WORKERS` bounds it with parses and rescans), and drops the sidecar of a report no mapping applies to. It runs when a mapping arrives or goes, when a report finishes parsing, when a retrace finishes (a mapping may have moved under it), and at start. A job streams `log.txt` twice and each mapping once, keeping only the classes the log names. A failed retrace records its sentence, removes the sidecar, and is shown on the Mappings page and the report's header.

The viewer reads the sidecar's text in place of the raw line and shows a mapped tag by its class's name; filters, chips and hides stay on the letters the log wrote. **Names** in the viewer toolbar (`n`; `names=raw` on the lines, search and related APIs) shows the log as written. Search matches a line by either text. Events and signatures keep the names the log wrote: the analysis groups on them, and turning them over would need a rescan, which clears dismissals (§8.4).

---

## 9. Data model

SQLite, `migrations/0001_init.sql`. Types are SQLite affinities; `ms` = epoch milliseconds INTEGER.

```sql
CREATE TABLE submissions (
  id              TEXT PRIMARY KEY,           -- ULID
  uploaded_at     INTEGER NOT NULL,           -- ms
  original_name   TEXT NOT NULL,
  container_type  TEXT NOT NULL,              -- zip|gzip|text
  sha256          TEXT NOT NULL UNIQUE,
  size_bytes      INTEGER NOT NULL,
  user_message    TEXT,
  feedback_reason TEXT,                       -- the Android feedback form's reason (10.2, migration 0008)
  versions        TEXT,                       -- JSON [{"v","line","ts"}]: the versions the lines carry, in time order (10.5, 0011)
  platform        TEXT NOT NULL DEFAULT 'android',
  parse_status    TEXT NOT NULL,              -- queued|parsing|ready|failed
  parse_error     TEXT,
  parsed_at       INTEGER,
  -- from SYSINFO
  sysinfo_time    INTEGER, manufacturer TEXT, model TEXT, product TEXT,
  os_version TEXT, os_build TEXT,            -- Android release/build id, or iOS version/build; platform-neutral names on purpose
  app_version     TEXT, app_version_code INTEGER, build_variant TEXT,
  locale TEXT, days_installed INTEGER, first_version INTEGER, package TEXT,
  trace_url       TEXT,
  -- derived
  content_start   INTEGER, content_end INTEGER,   -- ms
  utc_offset_min  INTEGER,
  line_count      INTEGER NOT NULL DEFAULT 0,
  entry_count     INTEGER NOT NULL DEFAULT 0,
  crash_count     INTEGER NOT NULL DEFAULT 0,
  error_count     INTEGER NOT NULL DEFAULT 0,
  exception_count INTEGER NOT NULL DEFAULT 0,
  worst_severity  TEXT,                          -- critical|high|medium|low|NULL
  flags           TEXT NOT NULL DEFAULT '[]'     -- JSON array of strings
);
CREATE INDEX ix_sub_uploaded ON submissions(uploaded_at);
CREATE INDEX ix_sub_content  ON submissions(content_start, content_end);
CREATE INDEX ix_sub_version  ON submissions(app_version);

CREATE TABLE sections (
  submission_id TEXT NOT NULL REFERENCES submissions(id) ON DELETE CASCADE,
  ordinal       INTEGER NOT NULL,
  title         TEXT NOT NULL,
  body          TEXT NOT NULL,                 -- raw text (prefix sections only; LOGGER/LOGCAT bodies are on disk)
  PRIMARY KEY (submission_id, ordinal)
);

CREATE TABLE kv (
  submission_id TEXT NOT NULL REFERENCES submissions(id) ON DELETE CASCADE,
  section       TEXT NOT NULL,                 -- e.g. SYSINFO, FEATURE FLAGS/Memory
  key           TEXT NOT NULL,
  value         TEXT,
  PRIMARY KEY (submission_id, section, key)
);
CREATE INDEX ix_kv_key ON kv(section, key, value);

CREATE TABLE jobs (
  submission_id TEXT NOT NULL REFERENCES submissions(id) ON DELETE CASCADE,
  job_id TEXT NOT NULL, factory_key TEXT, queue_key TEXT,
  create_time INTEGER, next_run INTEGER, run_attempt INTEGER, max_attempts INTEGER,
  lifespan INTEGER, is_running INTEGER, memory_only INTEGER,
  PRIMARY KEY (submission_id, job_id)
);
CREATE TABLE job_constraints (submission_id TEXT NOT NULL REFERENCES submissions(id) ON DELETE CASCADE, job_id TEXT NOT NULL, factory_key TEXT, memory_only INTEGER);
CREATE TABLE job_dependencies (submission_id TEXT NOT NULL REFERENCES submissions(id) ON DELETE CASCADE, job_id TEXT NOT NULL, depends_on TEXT NOT NULL);

CREATE TABLE metrics (
  submission_id TEXT NOT NULL REFERENCES submissions(id) ON DELETE CASCADE,
  event TEXT NOT NULL, split TEXT NOT NULL DEFAULT '',   -- '' = event-level row
  count INTEGER, p50 INTEGER, p90 INTEGER, p99 INTEGER,
  PRIMARY KEY (submission_id, event, split)
);

CREATE TABLE submission_logs (                 -- 0004: the logs inside an upload (2i.7, 2.10)
  submission_id TEXT NOT NULL REFERENCES submissions(id) ON DELETE CASCADE,
  ordinal       INTEGER NOT NULL,              -- position in the upload
  name          TEXT NOT NULL,                 -- member name, or the upload's file name
  sha256        TEXT NOT NULL,                 -- of the member's decompressed text
  size_bytes    INTEGER NOT NULL,
  line_start    INTEGER,                       -- first line in log.txt; NULL when skipped
  line_count    INTEGER,
  duplicate_of  TEXT,                          -- the submission that already holds this log
  PRIMARY KEY (submission_id, ordinal)
);

CREATE TABLE threads (
  submission_id TEXT NOT NULL REFERENCES submissions(id) ON DELETE CASCADE,
  tid INTEGER NOT NULL, name TEXT NOT NULL,
  PRIMARY KEY (submission_id, tid)
);

CREATE TABLE power_history (
  submission_id TEXT NOT NULL REFERENCES submissions(id) ON DELETE CASCADE,
  at INTEGER NOT NULL, event TEXT NOT NULL
);

CREATE TABLE parse_warnings (
  submission_id TEXT NOT NULL REFERENCES submissions(id) ON DELETE CASCADE,
  section TEXT, line INTEGER, reason TEXT NOT NULL
);

CREATE TABLE signatures (
  id          INTEGER PRIMARY KEY,
  hash        TEXT NOT NULL UNIQUE,
  section     INTEGER NOT NULL,               -- 0 logger 1 logcat
  level       TEXT NOT NULL,
  tag         TEXT NOT NULL,
  normalized  TEXT NOT NULL,
  sample      TEXT NOT NULL,                  -- first raw message seen
  is_exception INTEGER NOT NULL DEFAULT 0,
  total_count INTEGER NOT NULL DEFAULT 0,
  file_count  INTEGER NOT NULL DEFAULT 0,
  first_seen  INTEGER, last_seen INTEGER,     -- ms (ts of entries)
  muted       INTEGER NOT NULL DEFAULT 0,
  muted_note  TEXT
);
CREATE INDEX ix_sig_counts ON signatures(muted, section, file_count DESC, total_count DESC);
CREATE VIRTUAL TABLE signatures_fts USING fts5(normalized, sample, tag, content='signatures', content_rowid='id');
-- triggers keep signatures_fts in sync (standard external-content pattern)

CREATE TABLE signature_occurrences (
  signature_id  INTEGER NOT NULL REFERENCES signatures(id) ON DELETE CASCADE,
  submission_id TEXT NOT NULL REFERENCES submissions(id) ON DELETE CASCADE,
  count         INTEGER NOT NULL,
  first_line    INTEGER NOT NULL,
  app_version   TEXT,                          -- version at time of first occurrence
  PRIMARY KEY (signature_id, submission_id)
);
CREATE INDEX ix_sigocc_sub ON signature_occurrences(submission_id);

CREATE TABLE tag_names (                       -- §8.6, migration 0009
  submission_id TEXT NOT NULL REFERENCES submissions(id) ON DELETE CASCADE,
  tag           TEXT NOT NULL,                 -- a short obfuscated class name, e.g. g7
  name          TEXT NOT NULL,                 -- the source file its frames name, e.g. UpdateApkJob
  PRIMARY KEY (submission_id, tag)
);

CREATE TABLE rules (
  id          INTEGER PRIMARY KEY,
  name        TEXT NOT NULL,
  kind        TEXT NOT NULL,
  scope       TEXT NOT NULL,
  level_in    TEXT NOT NULL DEFAULT '',       -- e.g. "WE"
  tag_regex   TEXT, msg_regex TEXT,
  msg_exclude_regex TEXT,                      -- migration 0010: messages the rule never fires on
  has_stack   INTEGER,                         -- NULL|0|1
  match_continuations INTEGER NOT NULL DEFAULT 0,
  min_count   INTEGER NOT NULL DEFAULT 1,
  severity    TEXT NOT NULL,
  enabled     INTEGER NOT NULL DEFAULT 1,
  builtin     INTEGER NOT NULL DEFAULT 0,
  created_at  INTEGER NOT NULL, updated_at INTEGER NOT NULL
);

CREATE TABLE events (
  id            INTEGER PRIMARY KEY AUTOINCREMENT,  -- never reused: rescans rewrite events (migration 0002)
  submission_id TEXT NOT NULL REFERENCES submissions(id) ON DELETE CASCADE,
  rule_id       INTEGER REFERENCES rules(id) ON DELETE SET NULL,
  kind          TEXT NOT NULL,
  severity      TEXT NOT NULL,
  section       INTEGER NOT NULL,
  line_start    INTEGER NOT NULL, line_end INTEGER NOT NULL,
  ts_ms         INTEGER,
  signature_id  INTEGER REFERENCES signatures(id) ON DELETE SET NULL,
  summary       TEXT NOT NULL,
  dismissed     INTEGER NOT NULL DEFAULT 0,
  dismiss_note  TEXT
);
CREATE INDEX ix_ev_sub ON events(submission_id, dismissed, line_start);
CREATE INDEX ix_ev_kind ON events(kind, severity, dismissed);

CREATE TABLE sessions (
  token_hash  TEXT PRIMARY KEY, created_at INTEGER NOT NULL, expires_at INTEGER NOT NULL
  -- role (0005); name (0012): what the reader called themself, task 11.5
);

-- who has seen and reviewed a report (0012, task 11.5)
CREATE TABLE report_views (submission_id TEXT REFERENCES submissions(id) ON DELETE CASCADE,
  name TEXT NOT NULL, first_at INTEGER NOT NULL, last_at INTEGER NOT NULL, PRIMARY KEY (submission_id, name));
CREATE TABLE reviews (submission_id TEXT PRIMARY KEY REFERENCES submissions(id) ON DELETE CASCADE,
  state TEXT NOT NULL CHECK (state IN ('reviewing','reviewed')), name TEXT NOT NULL, note TEXT, at INTEGER NOT NULL);

-- mapping files and what they reached (0013, task 13.1; §8.7)
CREATE TABLE mappings (version TEXT PRIMARY KEY, sha256 TEXT NOT NULL, size INTEGER NOT NULL, classes INTEGER NOT NULL,
  compiler TEXT, file_name TEXT NOT NULL, uploaded_at INTEGER NOT NULL, uploaded_by TEXT);
CREATE TABLE retraces (submission_id TEXT PRIMARY KEY REFERENCES submissions(id) ON DELETE CASCADE,
  mapping_key TEXT NOT NULL, state TEXT NOT NULL CHECK (state IN ('done','failed')), lines INTEGER NOT NULL DEFAULT 0,
  tags INTEGER NOT NULL DEFAULT 0, error TEXT, at INTEGER NOT NULL);
CREATE TABLE mapped_tags (submission_id TEXT REFERENCES submissions(id) ON DELETE CASCADE,
  tag TEXT NOT NULL, name TEXT NOT NULL, PRIMARY KEY (submission_id, tag));
-- tag_names_all: mapped_tags, then tag_names for the tags no mapping named (§8.6)

CREATE TABLE settings (key TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, applied_at INTEGER NOT NULL);
```

Not stored in SQLite: log lines, entries. They live in `log.txt` + `log.idx`.

---

## 10. HTTP surface

Every route except `GET /login`, `POST /login`, `GET /static/*` and `GET /healthz` needs a session, and which session depends on the route (§11, task 1.2): a read — the pages, fragments and `/api/` reads a viewer is shown — passes with the admin's or a viewer's session, or with none at all when `SIFT_VIEWER_ACCESS=open`; every state-changing request, the Rules, Settings and Mappings pages, the index rebuild and a delete confirmation need the admin's session. With the default `SIFT_VIEWER_ACCESS=admin` every route needs the admin's. htmx requests are detected by `HX-Request: true` and receive fragments; the same URL without the header returns the full page. JSON endpoints live under `/api/`.

### Pages and fragments

| Method · Path | Returns |
|---|---|
| `GET /login` · `POST /login` · `POST /logout` | login page; sets/clears cookie |
| `GET /` | Submissions page: timeline container + filter bar + list |
| `GET /submissions?mode=upload\|content&platform&from&to&version&os&device&severity&reason&q&page` | list fragment |
| `POST /submissions` | multipart upload; returns per-file result fragment |
| `GET /submissions/{id}` | Submission page: header card, tabs (Log, Logcat, Events, Sections, Jobs, Metrics) |
| `GET /submissions/{id}/events?show_dismissed` | events list fragment |
| `POST /submissions/{id}/rescan` · `POST /submissions/{id}/retry` · `DELETE /submissions/{id}` | actions; return updated fragments |
| `GET /submissions/{id}/download` | raw `log.txt` |
| `GET /analysis?platform&from&to&version&os&device&show_muted` | Analysis page |
| `GET /analysis/signatures?…&sort=files\|total&page` | top-signatures fragment |
| `GET /signatures/{id}` | Signature page: sample, counts, per-version breakdown, submissions list |
| `POST /signatures/{id}/mute` · `POST /signatures/{id}/unmute` | toggle |
| `POST /events/{id}/dismiss` · `POST /events/{id}/undismiss` | toggle; optional `note` |
| `GET /rules` · `POST /rules` · `PUT /rules/{id}` · `POST /rules/{id}/toggle` · `DELETE /rules/{id}` · `POST /rules/{id}/clone` | rules CRUD; built-ins reject PUT/DELETE |
| `POST /rescan` | queue rescan of all ready submissions |
| `GET /settings` | show config (read-only), storage usage, version |
| `GET /mappings` · `GET /mappings/table` | Mappings page (§8.7): every version the Android reports carry, its mapping and how many reports it reached; the table polls while a retrace runs |
| `POST /mappings` | multipart `_csrf`, `version`, `mapping` (the file); a missing version is taken from the file's name; 303 to `/mappings?uploaded=` |
| `POST /mappings/delete` | `version`; its reports read as written again |

### JSON API (consumed by the JS modules)

`GET /api/timeline?mode=upload|content&from&to&bucket=hour|day|week|month&tz&wkst&width` →
```json
{"buckets":[{"t":1633392000000,"clean":3,"low":1,"medium":0,"high":2,"critical":1,"ids":["01H…"]}], "bucket":"day"}
```
In `content` mode a submission contributes to every bucket its `[content_start, content_end]` overlaps.

`GET /api/submissions/{id}/lines?section=logger|logcat&offset=0&limit=200&levels=WE&tags=JobRunner,SignalWebSocket&thread=26&version=5.24.7&fold=1` →
```json
{"total":149213,"matched":812,"offset":0,
 "lines":[{"n":4021,"e":3310,"lvl":"W","tag":"AttachmentDownloadJob","thr":"25","ver":"5.24.7","ts":"2021-10-05 13:12:44.517 EDT","ts_ms":1633453964517,"msg":"Experienced exception…","stack":3,"ev":[17]}]}
```
`offset` is in **matched entries** when filters are present. `fold=1` returns one item per entry with `stack` = folded line count; `fold=0` returns raw lines. `ev` lists event ids on that entry. With a mapping (§8.7) the response carries `"mapped":true`, each line's text reads with the source's names, and a tag the mapping names has `tagName` with `tagMapped:true`; `names=raw` (also on search and related) returns the lines as written.

`GET /api/submissions/{id}/search?section&q&regex=0|1&case=0|1&limit=500` → `{"matches":[{"n":4021,"e":3310}], "truncated":false}` — streaming scan of `log.txt`; `q` ≥ 2 chars.

`GET /api/submissions/{id}/related?job=JOB::…` or `?recipient=42` → `{"jobs":[…],"lines":[…]}` — lines whose text contains the id (scan), plus the JOBS row.

`GET /api/submissions/{id}/events` → events with line numbers, for gutter markers.

`GET /api/threads/{id}` → `{ "26":"SignalExecutors.UNBOUNDED-1", … }` for hover resolution.

### Response conventions
- Fragments carry `HX-Trigger` headers (`submission-updated`, `rules-changed`) so lists refresh without full reloads.
- Long actions (rescan-all) return `202` with a fragment that polls `GET /jobs` every 2 s via `hx-trigger="every 2s"` until idle.
- Errors: `4xx/5xx` with a fragment containing a single sentence; htmx `hx-target-error` swaps it into an inline notice.

---

## 11. Authentication and security

- `SIFT_ADMIN_PASSWORD` is either plaintext or `bcrypt:$2a$…`. Plaintext is compared with `subtle.ConstantTimeCompare` after being hashed once at startup (so the plaintext never sits in memory after boot).
- Session: 32 random bytes, base64url, stored hashed (SHA-256) in `sessions`, cookie `sift_session`, `HttpOnly`, `SameSite=Lax`, `Secure` only if `SIFT_COOKIE_SECURE=true` (default false — LAN over HTTP is the expected deployment).
- Login rate limit: 5 failures per 15 min per IP, then 429 for 15 min. In-memory.
- Roles (task 1.2): a session is the admin's or a viewer's (`sessions.role`, migration 0005). Every state-changing request, the Rules and Settings pages, the index rebuild and a delete confirmation need the admin's session; a read passes for a viewer's session, or for anyone when `SIFT_VIEWER_ACCESS=open`. `SIFT_VIEWER_ACCESS=password` lets a viewer sign in with `SIFT_VIEWER_PASSWORD` on the same login form (the admin password is tried first, so the two must differ); the default `admin` keeps every page behind the admin login. A viewer's refused write answers 403 ("Only the admin can do that.") or sends the page to `/login?reason=admin`; the templates render no write control for a viewer, so the refusal is a guard, not a path anyone is meant to hit.
- Names (task 11.5): Sift has no accounts, so a session carries the name its reader gives at sign-in or from the top bar (`sessions.name`, migration 0012; at most 40 characters, no control characters), and the browser keeps it in a `sift_name` cookie to offer at the next sign-in. `POST /session/name` and `POST /submissions/{id}/review` are the two writes a viewer's session may make (11.6) — who looked, never what a report holds; with the viewer password the name is required, and in open mode a name alone (`POST /login` with no password, refused when `Sec-Fetch-Site` says cross-site) starts a viewer session, which the top bar offers any reader without one. Opening a report records the named reader in `report_views`; a review (reviewing, reviewed with a note, or none) writes `reviews`, which the report's header, the list's Review column and its `review=` filter show.
- CSRF: all state-changing routes require header `HX-Request: true` or a hidden form token derived from the session; the cookie is `SameSite=Lax`, which blocks cross-site POSTs in modern browsers. Both together are sufficient for a LAN tool.
- Uploads: size cap, zip-slip protection, decompression bomb guard (reject if decompressed > 8 × compressed or > 256 MB), path components never taken from the archive.
- Headers: `Content-Security-Policy: default-src 'self'`; `X-Content-Type-Options: nosniff`; `Referrer-Policy: no-referrer`.
- Log content is rendered via `html/template` (auto-escaped). The viewer builds DOM via `textContent`, never `innerHTML` with log text.
- No outbound network calls anywhere in Sift's code. The one exception is the admin's import from MinIO (task 11.14, accepted by the owners). Sift starts the command in `SIFT_MINIO_COMMAND`, which may reach the network, only when the admin presses Import. The command's environment has Sift's passwords removed, and it fills a folder under `DATA_DIR/tmp` that Sift then reads through the upload's `Receive`. `TestOnlyTheImportStartsPrograms` keeps `os/exec` to `internal/ingest/import.go`.

---

## 12. Timeline

Computed server-side from `submissions` only (no raw reads).

- **Upload mode**: bucket by `uploaded_at` in the browser's local day (client sends `tz` offset).
- **Content mode**: bucket by overlap of `[content_start, content_end]` with each day; a submission spanning two days counts in both.
- Bucket = `day` by default; `hour` when the visible range ≤ 3 days; `week` (the viewer's week, `wkst`) when the day columns would not fit the canvas width the client sends (`width`, a column is ≥ 3 px + 2 px gap); `month` (local calendar months) when weeks would not fit either (9.4). The newest bucket is always drawn: when not even months fit, the oldest months drop off and the response's `dropped` counts the submissions left out, which the canvas prints as "N older reports not shown". "All" never starts at hours and spans at least 7 days (8.20). A range that crosses a year dates its labels with the year; the canvas is a `group` named by what it draws and each drawn column an `img` named like its tooltip (9.7).
- Severity color = `worst_severity`; `clean` when NULL.
- Timeline.js draws a stacked bar per bucket on a `<canvas>`, with hover tooltip (date, counts) and click/drag-select emitting a `range-selected` event that sets `from`/`to` hidden inputs and triggers the htmx list refresh. Zoom: wheel over canvas changes range ×2 around cursor; buttons for 7d / 30d / 90d / all. Range and mode are reflected in the URL query so views are shareable.

---

## 13. Viewer

viewer.js on the submission page:

- Fetches `/api/submissions/{id}/lines` in windows of 200 entries, virtualized: renders only visible rows plus 50 above/below; row height fixed (monospace, 20 px); a spacer div sizes the scroll area to `matched × 20`.
- Filters (level toggles V/D/I/W/E, tag multiselect, thread, version, section tab) are in the URL query and re-fetch from offset 0.
- Search: calls `/search`, receives match line numbers, highlights matches in visible rows (client-side `indexOf` on `msg`), `Enter`/`Shift+Enter` cycles matches by scrolling to the window containing the match's entry index. Because filters change entry indexing, search results are displayed as "N matches (M hidden by filters)" and jumping to a hidden match temporarily clears filters with a notice.
- Events: gutter dot per event (color by severity); `]` / `[` keys jump to next/previous non-dismissed event; an events side panel lists them and scrolls on click.
- Stack folding: entries with `stack > 0` render the first line with a chevron and "+N frames"; expanding fetches `fold=0` for that entry's line range.
- Ids: `JOB::…` and `RecipientId::…` tokens are wrapped in `<button>`s that open the related-lines drawer.
- Thread hover: title attribute resolved from `/api/threads/{id}` (fetched once per page).
- Copy: selecting rows and pressing `Ctrl+C` copies raw lines (the DOM keeps the raw text in a data attribute).

Rendering is `document.createElement` + `textContent`; each row is `div.row > span.n, span.ts, span.thr, span.lvl, span.tag, span.msg`. Colors via CSS classes `lvl-V … lvl-E` (see design spec).

---

## 14. Analysis queries

All from SQLite; every query filtered by the same parameters (platform, date range on `uploaded_at` or `content_start`, `app_version`, `os_version`, `model`).

- Summary: `COUNT(*)` submissions, `SUM(crash_count)`, `SUM(error_count)`, `SUM(exception_count)`, `COUNT(*) FILTER (WHERE crash_count>0)`.
- Top signatures: join `signature_occurrences` → `signatures`, filtered by submission predicates, `GROUP BY signature_id`, order by `COUNT(DISTINCT submission_id)` or `SUM(count)`, exclude muted unless asked, exclude LOGCAT unless asked, level filter (default `WE` for the top list; separate "all levels" list for pure recurrence).
- Top exceptions: same with `is_exception=1`.
- Top tags: `GROUP BY tag` over occurrences.
- Version table: `GROUP BY app_version` with crash/error/exception sums and submission counts, ordered by version code desc.
- Signature page: per-version counts, per-model counts, submissions list with first-line links (`/submissions/{id}#L{first_line}`).
- Metrics (later): `metrics` grouped by version → p50/p90 of `cold-start-conversation-list`.

Query budget: every analysis page must render in < 300 ms with 1 000 submissions and 200 k signature rows. Indexes above are designed for that; verify in the performance task.

---

## 15. Configuration

See `02-agent-instructions.md` §Environment. Additional optional vars: `SIFT_APP_PACKAGE_PREFIX` (default `org.thoughtcrime.securesms`; Android `top_app_frame`), `SIFT_IOS_APP_PREFIX` (default settled by 2i.0a; iOS `top_app_frame`), `SIFT_COOKIE_SECURE` (default `false`), `SIFT_BIND` (default `0.0.0.0`), `SIFT_MINIO_COMMAND` (unset: no import) and `SIFT_MINIO_TIMEOUT` (default `10m`) for the admin's import from MinIO (task 11.14). All of them are in the env table in `02-agent-instructions.md`. `GET /settings` displays effective values with the password redacted.

---

## 16. Deployment

**Dockerfile**
```dockerfile
FROM golang:1-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /sift ./cmd/sift

FROM gcr.io/distroless/static:nonroot
COPY --from=build /sift /sift
VOLUME ["/data"]
EXPOSE 8080
USER nonroot
ENTRYPOINT ["/sift"]
```

**docker-compose.yml**
```yaml
services:
  sift:
    image: sift:latest
    build: .
    ports: ["${SIFT_PORT:-8080}:8080"]
    volumes: ["sift-data:/data"]
    env_file: .env
    restart: unless-stopped
volumes:
  sift-data:
```

`.env.example` lists every variable with its default. `/healthz` returns `200 ok` after migrations complete. Image target ≤ 20 MB for Sift, plus the `mc` the build stage builds at a pinned version and the final stage copies to `/usr/bin/mc` for Import from MinIO (task 13.6; 49.57 MB in all); verify with `make size`.

---

## 17. Performance budgets and failure handling

| Operation | Budget |
|---|---|
| Parse + index + analyze a 15 MB log | ≤ 3 s, ≤ 40 MB peak RSS per worker |
| Viewer window (200 entries, filtered) | ≤ 30 ms server |
| In-file search, 15 MB | ≤ 150 ms |
| Timeline (1 000 submissions) | ≤ 50 ms |
| Analysis page | ≤ 300 ms |
| Upload of 100 × 3 MB zips | no per-file failure due to memory; sequential batches of 5 |

Failure behaviour:
- Parser never panics on input; every grammar mismatch is a warning or continuation. Fuzz test the LOGGER/LOGCAT line parsers and the banner splitter.
- Worker crash on one file marks it `failed` with the reason; other files continue.
- Disk full → upload returns a sentence; nothing partially written survives (atomic rename).
- DB locked → retried by `busy_timeout`; if a write still fails, surface the error; never swallow.
- Corrupt or missing `log.idx` for a `ready` submission → rebuilt on demand from `log.txt` (reparse without re-analysis), with a warning logged.

---

## 18. Platforms: Android and iOS

**v1 ships both.** This section was written as an extension point and is now a build requirement; the design below is unchanged, only its timing is.

The parser is selected by `platform`, detected at ingestion by sniffing the first lines (`Detect(r) (platform string, ok bool)`). `parse.Parser` is an interface:

```go
type Parser interface {
    Parse(r io.Reader, sink EntrySink) (*Report, error)
}
```

`Report` holds prefix data in the same generic shapes (`kv`, `sections`, `threads`, `metrics`). Entry fields are platform-neutral (section, level, tag, thread, ts, msg, stack). The sidecar, analyzer, viewer, and analysis layer never look at platform except for display and filtering. Adding a platform = one new package implementing `Parser` + a `Detect` case + built-in rules with `scope` tied to platform.

Because iOS is in v1, the schema carries platform from the first migration rather than a later one: `submissions.platform` (`NOT NULL DEFAULT 'android'`) and `rules.platform` (nullable; NULL = every platform) are in `0001_init.sql`. Migrations are append-only, so this is not deferrable.

Rule evaluation filters on platform: a submission is matched only against rules whose platform is its own or NULL. Everything downstream of `parse` — sidecar, normalizer, signatures, events, viewer, timeline, analysis — stays platform-blind. Two exceptions, both cosmetic: submissions display which platform they are, and the shared filter bar can filter by it.

The iOS format has no reference document or mock yet. Both are prerequisites, tracked as tasks 2i.0a and 2i.0b; the grammar is not to be inferred from the Android format.

---

## 19. Open items

- Zip member names for log and user message — confirm with owner; extractor currently sniffs by content.
- Whether LOGCAT signatures should be counted in "most recurring" by default (currently no).
- Whether to compress `log.txt` at rest (currently no; disk is traded for RAM).
- iOS log format: block structure, line grammar, timestamp and zone handling, crash shapes. Blocked on real sample logs from the owner — see 2i.0a.
- Whether any iOS log level has no Android counterpart, and if so how it maps onto the shared level set used by the viewer and rules.
