// Package analyze runs after parsing: signature normalization, the
// data-driven rule engine, event detection, and rescan. It replays
// entries from the sidecar index and never touches the raw log itself.
// See docs/03-system-architecture.md §8.
package analyze
