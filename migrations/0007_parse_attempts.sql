-- 0007: count the parses a submission has started (task 8.11).
--
-- A worker claims a queued submission by setting it parsing; a process
-- killed mid-parse leaves it parsing, and the next start requeues it. A
-- file that kills the process every time (out of memory, say) would be
-- requeued forever and take the service down on every start. Each claim
-- now adds one to parse_attempts; a finished parse, ready or failed, and a
-- retry reset it; and a submission found parsing at start that has already
-- been attempted the maximum number of times is marked failed instead of
-- requeued.

ALTER TABLE submissions ADD COLUMN parse_attempts INTEGER NOT NULL DEFAULT 0;
