-- 0009: the names a log's stack frames give its obfuscated tags (task 10.3).
--
-- An obfuscated Android build logs under short class names ("g7"); a frame
-- such as "at x3.g7.u(UpdateApkJob.java:3)" names the source file the
-- class was compiled from. The analyzer records, per submission, the tags
-- whose frames name one file in one package, and a rescan rewrites them.
-- They are a reading aid shown beside the tag, never part of a signature.

CREATE TABLE tag_names (
  submission_id TEXT NOT NULL REFERENCES submissions(id) ON DELETE CASCADE,
  tag           TEXT NOT NULL,
  name          TEXT NOT NULL,
  PRIMARY KEY (submission_id, tag)
);
