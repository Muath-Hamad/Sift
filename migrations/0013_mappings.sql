-- 0013: mapping files that turn an obfuscated Android build's names back
-- into its source's (task 13.1).
--
-- An admin uploads the R8 or ProGuard mapping.txt a release build wrote,
-- for the app version its logs carry ("5.24.7.40", as every LOGGER line
-- starts). The file itself lives in DATA_DIR/mappings/<sha256>.txt; this
-- row says which version it is for. One mapping per version: a new upload
-- for a version replaces the old.
--
-- retraces records, per report, which mappings its retrace.idx sidecar was
-- written with (mapping_key, "version@sha256" sorted and joined by ","),
-- so a mapping that arrives, changes or goes sends exactly the reports it
-- touches back through the retrace — and a restart picks up where it was.
--
-- mapped_tags are the tag names a mapping gives a report, kept apart from
-- the names its stack frames taught the analysis (tag_names, 0009): a
-- rescan clears and relearns those, and must not take the exact ones with
-- it. tag_names_all is what readers read: the mapping's name where there
-- is one, else the learned one.

CREATE TABLE mappings (
  version     TEXT PRIMARY KEY,
  sha256      TEXT NOT NULL,
  size        INTEGER NOT NULL,
  classes     INTEGER NOT NULL,
  compiler    TEXT,
  file_name   TEXT NOT NULL,
  uploaded_at INTEGER NOT NULL,
  uploaded_by TEXT
);

CREATE TABLE retraces (
  submission_id TEXT PRIMARY KEY REFERENCES submissions(id) ON DELETE CASCADE,
  mapping_key   TEXT NOT NULL,
  state         TEXT NOT NULL CHECK (state IN ('done', 'failed')),
  lines         INTEGER NOT NULL DEFAULT 0,
  tags          INTEGER NOT NULL DEFAULT 0,
  error         TEXT,
  at            INTEGER NOT NULL
);

CREATE TABLE mapped_tags (
  submission_id TEXT NOT NULL REFERENCES submissions(id) ON DELETE CASCADE,
  tag           TEXT NOT NULL,
  name          TEXT NOT NULL,
  PRIMARY KEY (submission_id, tag)
);

CREATE VIEW tag_names_all AS
  SELECT submission_id, tag, name FROM mapped_tags
  UNION ALL
  SELECT t.submission_id, t.tag, t.name FROM tag_names t
   WHERE NOT EXISTS (SELECT 1 FROM mapped_tags m WHERE m.submission_id = t.submission_id AND m.tag = t.tag);
