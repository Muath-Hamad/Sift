// Package analyze turns the parsed entry stream into signatures and events
// (docs/03-system-architecture.md §8). It runs after parsing and on
// rescan, replaying log.txt through the platform parser a second time so
// parse and analysis stay independent and analysis can be rerun alone.
//
// Dependency direction (docs/02-agent-instructions.md): analyze imports
// parse, store and files, never ingest or web, and never a platform
// package — the registry hands it the parser.
package analyze
