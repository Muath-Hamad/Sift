// Package store opens the SQLite database, applies the embedded
// migrations, and exposes typed queries. One write connection, a small
// read pool, WAL mode. See docs/03-system-architecture.md §3 and §9.
package store
