-- 0012: who has seen and reviewed a report (task 11.5).
--
-- Sift signs people in with shared passwords, so a session had no name.
-- A session now carries the name its reader gives at sign-in or later from
-- the top bar. Opening a report records that name against it (report_views),
-- and the admin can say a report is in review or reviewed, under their
-- name, with a note (reviews). Both go with the report when it is deleted.

ALTER TABLE sessions ADD COLUMN name TEXT;

CREATE TABLE report_views (
  submission_id TEXT NOT NULL REFERENCES submissions(id) ON DELETE CASCADE,
  name          TEXT NOT NULL,
  first_at      INTEGER NOT NULL,
  last_at       INTEGER NOT NULL,
  PRIMARY KEY (submission_id, name)
);

CREATE TABLE reviews (
  submission_id TEXT PRIMARY KEY REFERENCES submissions(id) ON DELETE CASCADE,
  state         TEXT NOT NULL CHECK (state IN ('reviewing', 'reviewed')),
  name          TEXT NOT NULL,
  note          TEXT,
  at            INTEGER NOT NULL
);
CREATE INDEX ix_reviews_state ON reviews(state);
