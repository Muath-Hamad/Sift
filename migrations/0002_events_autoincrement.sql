-- 0002: events get ids that are never reused.
--
-- A rescan (§8.4) deletes and rewrites a submission's events. With a plain
-- INTEGER PRIMARY KEY SQLite hands the new rows the freed numbers, so a
-- page opened before the rescan could dismiss the wrong event afterwards,
-- and the 5.4 acceptance ("it returns with a new id") could not hold.
-- AUTOINCREMENT never reuses an id. SQLite cannot change a primary key in
-- place, so the table is rebuilt; the copy keeps every existing id.

CREATE TABLE events_v2 (
  id            INTEGER PRIMARY KEY AUTOINCREMENT,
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
INSERT INTO events_v2 (id, submission_id, rule_id, kind, severity, section, line_start, line_end, ts_ms, signature_id, summary, dismissed, dismiss_note)
  SELECT id, submission_id, rule_id, kind, severity, section, line_start, line_end, ts_ms, signature_id, summary, dismissed, dismiss_note FROM events;
DROP TABLE events;
ALTER TABLE events_v2 RENAME TO events;
CREATE INDEX ix_ev_sub  ON events(submission_id, dismissed, line_start);
CREATE INDEX ix_ev_kind ON events(kind, severity, dismissed);
