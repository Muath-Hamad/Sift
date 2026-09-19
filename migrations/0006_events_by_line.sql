-- 0006: an index that finds a submission's events by line (task 8.19).
--
-- The viewer's gutter used to load every event of a submission on every
-- lines-API window: 21 ms of the 30 ms budget on the reference iOS log,
-- 280 ms on a log with 100 000 events. The lines API now asks only for
-- the events overlapping the window it serves, and ] / [ ask for the next
-- event line; both walk this index. It covers line_end so an event that
-- ends before the window is rejected without reading the row, and it
-- carries dismissed so the default view (§8.5) is an equality, not a
-- filter.

CREATE INDEX ix_ev_lines ON events(submission_id, section, dismissed, line_start, line_end);
