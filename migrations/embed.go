// Package migrations embeds the numbered SQL files that define the
// schema. Files are applied in filename order by store.Migrate and are
// append-only: never edit one that has been committed — add the next
// number. See docs/03-system-architecture.md §9.
package migrations

import "embed"

// FS holds every *.sql migration, e.g. 0001_init.sql.
//
//go:embed *.sql
var FS embed.FS
