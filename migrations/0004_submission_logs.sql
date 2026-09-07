-- 0004: the logs inside a submission (task 2i.7; 2.11 adds the skipped ones).
--
-- An iOS report zips up to five logs (rolled main-app files, the share
-- extension, the notification service extension). ingest writes them into
-- one log.txt, each behind a banner line, and keeps here what it knew about
-- each member: its name, the hash and size of its decompressed text, and
-- the lines it occupies. A duplicate member (2.11) is recorded with no
-- line range and the submission that already holds it.
--
-- Every submission so far holds exactly one log — its whole log.txt — so
-- the rows for them are written from what submissions already records.

CREATE TABLE submission_logs (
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
CREATE INDEX ix_submission_logs_sha ON submission_logs(sha256);

INSERT INTO submission_logs (submission_id, ordinal, name, sha256, size_bytes, line_start, line_count)
  SELECT id, 0, original_name, sha256, size_bytes, 1, line_count FROM submissions;
