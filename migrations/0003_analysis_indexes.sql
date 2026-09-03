-- 0003: two indexes the §14 top lists need at the §17 scale.
--
-- 0001 gave `signatures` one covering index, ix_sig_counts (muted,
-- section, file_count DESC, total_count DESC). It serves the analysis
-- page's default list — "Recurring problems, by files" — in about a
-- millisecond. The other two lists on the page had nothing to walk and
-- sorted the whole table on every request. Measured on task 6.1's
-- generator (1 000 submissions, 189 000 signatures, 199 000 occurrences):
--
--   by occurrences   236 ms  ->  under 1 ms
--   exceptions        42 ms  ->  under 1 ms
--
-- ix_sig_exc is partial: exceptions are a few percent of signatures, so
-- the index stays small and is only consulted by the query that asks for
-- them. It carries no `section` column because the exceptions panel spans
-- both log streams.

CREATE INDEX ix_sig_totals ON signatures(muted, section, total_count DESC, file_count DESC);
CREATE INDEX ix_sig_exc    ON signatures(muted, file_count DESC, total_count DESC) WHERE is_exception = 1;
