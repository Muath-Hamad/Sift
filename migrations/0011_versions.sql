-- 0011: the app versions a log's lines carry, with where each starts (task 10.5).
--
-- Every Android LOGGER line starts with the version that wrote it and an
-- iOS launch block names the version of that launch, so one log can span
-- an update: the Android oracle runs on 5.24.7.37 up to line 1016 and on
-- 5.24.7.40 from line 1017. The analysis pass records them here in the
-- order they first appear in time, as JSON
-- [{"v":"5.24.7.37","line":669,"ts":…}, …]; a rescan fills the column for
-- reports parsed before.

ALTER TABLE submissions ADD COLUMN versions TEXT;
