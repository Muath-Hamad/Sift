-- 0001_init: the full v1 schema from docs/03-system-architecture.md §9.
-- Integer times are epoch milliseconds. Platform columns are here from the
-- first migration because iOS ships in v1 (§18).

CREATE TABLE submissions (
  id              TEXT PRIMARY KEY,           -- ULID
  uploaded_at     INTEGER NOT NULL,
  original_name   TEXT NOT NULL,
  container_type  TEXT NOT NULL,              -- zip|gzip|text
  sha256          TEXT NOT NULL UNIQUE,
  size_bytes      INTEGER NOT NULL,
  user_message    TEXT,
  platform        TEXT NOT NULL DEFAULT 'android',
  parse_status    TEXT NOT NULL,              -- queued|parsing|ready|failed
  parse_error     TEXT,
  parsed_at       INTEGER,
  -- from the prefix sections (SYSINFO on Android, the iOS equivalent on iOS)
  sysinfo_time    INTEGER,
  manufacturer    TEXT,
  model           TEXT,
  product         TEXT,
  os_version      TEXT,                       -- Android release or iOS version
  os_build        TEXT,
  app_version     TEXT,
  app_version_code INTEGER,
  build_variant   TEXT,
  locale          TEXT,
  days_installed  INTEGER,
  first_version   INTEGER,
  package         TEXT,
  trace_url       TEXT,
  -- derived
  content_start   INTEGER,
  content_end     INTEGER,
  utc_offset_min  INTEGER,
  line_count      INTEGER NOT NULL DEFAULT 0,
  entry_count     INTEGER NOT NULL DEFAULT 0,
  crash_count     INTEGER NOT NULL DEFAULT 0,
  error_count     INTEGER NOT NULL DEFAULT 0,
  exception_count INTEGER NOT NULL DEFAULT 0,
  worst_severity  TEXT,                       -- critical|high|medium|low|NULL
  flags           TEXT NOT NULL DEFAULT '[]'  -- JSON array of strings
);
CREATE INDEX ix_sub_uploaded ON submissions(uploaded_at);
CREATE INDEX ix_sub_content  ON submissions(content_start, content_end);
CREATE INDEX ix_sub_version  ON submissions(app_version);
CREATE INDEX ix_sub_platform ON submissions(platform);
CREATE INDEX ix_sub_status   ON submissions(parse_status);

CREATE TABLE sections (
  submission_id TEXT NOT NULL REFERENCES submissions(id) ON DELETE CASCADE,
  ordinal       INTEGER NOT NULL,
  title         TEXT NOT NULL,
  body          TEXT NOT NULL,                -- raw text; LOGGER/LOGCAT bodies stay on disk
  PRIMARY KEY (submission_id, ordinal)
);

CREATE TABLE kv (
  submission_id TEXT NOT NULL REFERENCES submissions(id) ON DELETE CASCADE,
  section       TEXT NOT NULL,                -- e.g. SYSINFO, FEATURE FLAGS/Memory
  key           TEXT NOT NULL,
  value         TEXT,
  PRIMARY KEY (submission_id, section, key)
);
CREATE INDEX ix_kv_key ON kv(section, key, value);

CREATE TABLE jobs (
  submission_id TEXT NOT NULL REFERENCES submissions(id) ON DELETE CASCADE,
  job_id        TEXT NOT NULL,
  factory_key   TEXT,
  queue_key     TEXT,
  create_time   INTEGER,
  next_run      INTEGER,
  run_attempt   INTEGER,
  max_attempts  INTEGER,
  lifespan      INTEGER,
  is_running    INTEGER,
  memory_only   INTEGER,
  PRIMARY KEY (submission_id, job_id)
);
CREATE TABLE job_constraints (
  submission_id TEXT NOT NULL REFERENCES submissions(id) ON DELETE CASCADE,
  job_id        TEXT NOT NULL,
  factory_key   TEXT,
  memory_only   INTEGER
);
CREATE INDEX ix_jobcon_sub ON job_constraints(submission_id, job_id);
CREATE TABLE job_dependencies (
  submission_id TEXT NOT NULL REFERENCES submissions(id) ON DELETE CASCADE,
  job_id        TEXT NOT NULL,
  depends_on    TEXT NOT NULL
);
CREATE INDEX ix_jobdep_sub ON job_dependencies(submission_id, job_id);

CREATE TABLE metrics (
  submission_id TEXT NOT NULL REFERENCES submissions(id) ON DELETE CASCADE,
  event         TEXT NOT NULL,
  split         TEXT NOT NULL DEFAULT '',     -- '' = event-level row
  count         INTEGER,
  p50           INTEGER,
  p90           INTEGER,
  p99           INTEGER,
  PRIMARY KEY (submission_id, event, split)
);

CREATE TABLE threads (
  submission_id TEXT NOT NULL REFERENCES submissions(id) ON DELETE CASCADE,
  tid           INTEGER NOT NULL,
  name          TEXT NOT NULL,
  PRIMARY KEY (submission_id, tid)
);

CREATE TABLE power_history (
  submission_id TEXT NOT NULL REFERENCES submissions(id) ON DELETE CASCADE,
  at            INTEGER NOT NULL,
  event         TEXT NOT NULL
);
CREATE INDEX ix_power_sub ON power_history(submission_id, at);

CREATE TABLE parse_warnings (
  submission_id TEXT NOT NULL REFERENCES submissions(id) ON DELETE CASCADE,
  section       TEXT,
  line          INTEGER,
  reason        TEXT NOT NULL
);
CREATE INDEX ix_warn_sub ON parse_warnings(submission_id);

CREATE TABLE signatures (
  id           INTEGER PRIMARY KEY,
  hash         TEXT NOT NULL UNIQUE,
  section      INTEGER NOT NULL,              -- 0 logger 1 logcat
  level        TEXT NOT NULL,
  tag          TEXT NOT NULL,
  normalized   TEXT NOT NULL,
  sample       TEXT NOT NULL,                 -- first raw message seen
  is_exception INTEGER NOT NULL DEFAULT 0,
  total_count  INTEGER NOT NULL DEFAULT 0,
  file_count   INTEGER NOT NULL DEFAULT 0,
  first_seen   INTEGER,
  last_seen    INTEGER,
  muted        INTEGER NOT NULL DEFAULT 0,
  muted_note   TEXT
);
CREATE INDEX ix_sig_counts ON signatures(muted, section, file_count DESC, total_count DESC);

-- External-content FTS5 index over signatures, kept in sync by triggers.
CREATE VIRTUAL TABLE signatures_fts USING fts5(
  normalized, sample, tag,
  content='signatures', content_rowid='id'
);
CREATE TRIGGER signatures_ai AFTER INSERT ON signatures BEGIN
  INSERT INTO signatures_fts(rowid, normalized, sample, tag)
    VALUES (new.id, new.normalized, new.sample, new.tag);
END;
CREATE TRIGGER signatures_ad AFTER DELETE ON signatures BEGIN
  INSERT INTO signatures_fts(signatures_fts, rowid, normalized, sample, tag)
    VALUES ('delete', old.id, old.normalized, old.sample, old.tag);
END;
CREATE TRIGGER signatures_au AFTER UPDATE ON signatures BEGIN
  INSERT INTO signatures_fts(signatures_fts, rowid, normalized, sample, tag)
    VALUES ('delete', old.id, old.normalized, old.sample, old.tag);
  INSERT INTO signatures_fts(rowid, normalized, sample, tag)
    VALUES (new.id, new.normalized, new.sample, new.tag);
END;

CREATE TABLE signature_occurrences (
  signature_id  INTEGER NOT NULL REFERENCES signatures(id) ON DELETE CASCADE,
  submission_id TEXT NOT NULL REFERENCES submissions(id) ON DELETE CASCADE,
  count         INTEGER NOT NULL,
  first_line    INTEGER NOT NULL,
  app_version   TEXT,                         -- version at time of first occurrence
  PRIMARY KEY (signature_id, submission_id)
);
CREATE INDEX ix_sigocc_sub ON signature_occurrences(submission_id);

CREATE TABLE rules (
  id                  INTEGER PRIMARY KEY,
  name                TEXT NOT NULL,
  kind                TEXT NOT NULL,          -- crash|anr|blocked|exception|error|rule
  scope               TEXT NOT NULL,          -- logger|logcat|both|section
  platform            TEXT,                   -- android|ios|NULL = every platform
  level_in            TEXT NOT NULL DEFAULT '',
  tag_regex           TEXT,
  msg_regex           TEXT,
  has_stack           INTEGER,                -- NULL|0|1
  match_continuations INTEGER NOT NULL DEFAULT 0,
  min_count           INTEGER NOT NULL DEFAULT 1,
  severity            TEXT NOT NULL,          -- critical|high|medium|low
  enabled             INTEGER NOT NULL DEFAULT 1,
  builtin             INTEGER NOT NULL DEFAULT 0,
  created_at          INTEGER NOT NULL,
  updated_at          INTEGER NOT NULL
);
CREATE INDEX ix_rules_platform ON rules(platform, enabled);

CREATE TABLE events (
  id            INTEGER PRIMARY KEY,
  submission_id TEXT NOT NULL REFERENCES submissions(id) ON DELETE CASCADE,
  rule_id       INTEGER REFERENCES rules(id) ON DELETE SET NULL,
  kind          TEXT NOT NULL,
  severity      TEXT NOT NULL,
  section       INTEGER NOT NULL,
  line_start    INTEGER NOT NULL,
  line_end      INTEGER NOT NULL,
  ts_ms         INTEGER,
  signature_id  INTEGER REFERENCES signatures(id) ON DELETE SET NULL,
  summary       TEXT NOT NULL,
  dismissed     INTEGER NOT NULL DEFAULT 0,
  dismiss_note  TEXT
);
CREATE INDEX ix_ev_sub  ON events(submission_id, dismissed, line_start);
CREATE INDEX ix_ev_kind ON events(kind, severity, dismissed);

CREATE TABLE sessions (
  token_hash TEXT PRIMARY KEY,
  created_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL
);

CREATE TABLE settings (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
);
