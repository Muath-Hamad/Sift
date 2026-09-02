// Package files owns the DATA_DIR layout: per-submission directories,
// atomic writes (temp file, fsync, rename), and the sidecar index that
// gives filtered random access into a raw log without a table of lines.
// See docs/03-system-architecture.md §4 and §7.
package files
