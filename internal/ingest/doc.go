// Package ingest receives uploads and turns them into submissions:
// container sniffing (zip, gzip, text), safe extraction, dedup by
// content hash, and the worker pool that parses queued submissions.
// It asks parse.Detect which platform a log belongs to and never
// inspects the log format itself. See docs/03-system-architecture.md §5.
package ingest
