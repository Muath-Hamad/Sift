package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite" // registers the "sqlite" driver

	"github.com/Muath-Hamad/sift/migrations"
)

// DB wraps one SQLite file with two pools: a single writer connection so
// writes never contend with each other, and a small read pool. WAL mode
// lets readers proceed while a write is in flight.
type DB struct {
	Path string
	w    *sql.DB
	r    *sql.DB
}

// Pragmas applied to every connection, per docs/03-system-architecture.md §3.
var pragmas = []string{
	"journal_mode(WAL)",
	"busy_timeout(5000)",
	"foreign_keys(ON)",
	"synchronous(NORMAL)",
}

// Open opens (creating if necessary) the database at path.
func Open(path string) (*DB, error) {
	dsn := dsnFor(path)

	w, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open database %s for writing: %w", path, err)
	}
	w.SetMaxOpenConns(1)
	w.SetMaxIdleConns(1)
	w.SetConnMaxLifetime(0)

	r, err := sql.Open("sqlite", dsn)
	if err != nil {
		_ = w.Close()
		return nil, fmt.Errorf("open database %s for reading: %w", path, err)
	}
	r.SetMaxOpenConns(4)
	r.SetMaxIdleConns(4)
	r.SetConnMaxLifetime(0)

	// Touch the file through the writer so a bad path fails here, not on
	// the first query.
	if err := w.Ping(); err != nil {
		_ = w.Close()
		_ = r.Close()
		return nil, fmt.Errorf("open database %s: %w", path, err)
	}
	return &DB{Path: path, w: w, r: r}, nil
}

func dsnFor(path string) string {
	q := url.Values{}
	for _, p := range pragmas {
		q.Add("_pragma", p)
	}
	// modernc's DSN is "file:<path>?…"; the path is not URL-escaped.
	return "file:" + path + "?" + q.Encode()
}

// Writer is the single write connection. Use it for every statement that
// changes data or schema.
func (d *DB) Writer() *sql.DB { return d.w }

// Reader is the read pool.
func (d *DB) Reader() *sql.DB { return d.r }

// Close closes both pools.
func (d *DB) Close() error {
	return errors.Join(d.r.Close(), d.w.Close())
}

// Migrate applies every embedded migration that is not yet recorded in
// schema_migrations, in filename order, each in its own transaction.
// It is idempotent: a second call applies nothing and returns 0.
func (d *DB) Migrate(ctx context.Context) (applied int, err error) {
	return d.migrate(ctx, 0)
}

// migrate applies the pending migrations up to and including version
// last, or all of them when last is 0. Only a test stops short: it seeds
// the rows a later migration's backfill must find (task 10.2).
func (d *DB) migrate(ctx context.Context, last int) (applied int, err error) {
	if _, err := d.w.ExecContext(ctx,
		`CREATE TABLE IF NOT EXISTS schema_migrations (version INTEGER PRIMARY KEY, applied_at INTEGER NOT NULL)`,
	); err != nil {
		return 0, fmt.Errorf("create schema_migrations: %w", err)
	}

	done := map[int]bool{}
	rows, err := d.w.QueryContext(ctx, `SELECT version FROM schema_migrations`)
	if err != nil {
		return 0, fmt.Errorf("read schema_migrations: %w", err)
	}
	for rows.Next() {
		var v int
		if err := rows.Scan(&v); err != nil {
			rows.Close()
			return 0, err
		}
		done[v] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}

	files, err := listMigrations()
	if err != nil {
		return 0, err
	}
	for _, m := range files {
		if last > 0 && m.version > last {
			break
		}
		if done[m.version] {
			continue
		}
		body, err := fs.ReadFile(migrations.FS, m.name)
		if err != nil {
			return applied, fmt.Errorf("read migration %s: %w", m.name, err)
		}
		if err := d.applyOne(ctx, m.version, string(body)); err != nil {
			return applied, fmt.Errorf("apply migration %s: %w", m.name, err)
		}
		applied++
	}
	return applied, nil
}

func (d *DB) applyOne(ctx context.Context, version int, body string) error {
	tx, err := d.w.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after Commit

	if _, err := tx.ExecContext(ctx, body); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)`,
		version, time.Now().UnixMilli(),
	); err != nil {
		return err
	}
	return tx.Commit()
}

type migration struct {
	version int
	name    string
}

// listMigrations returns the embedded *.sql files sorted by their numeric
// prefix. A file whose name does not start with NNNN_ is an error, not a
// silent skip.
func listMigrations() ([]migration, error) {
	entries, err := fs.ReadDir(migrations.FS, ".")
	if err != nil {
		return nil, err
	}
	var out []migration
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".sql") {
			continue
		}
		prefix, _, ok := strings.Cut(name, "_")
		v, convErr := strconv.Atoi(prefix)
		if !ok || convErr != nil {
			return nil, fmt.Errorf("migration %q is not named NNNN_description.sql", name)
		}
		out = append(out, migration{version: v, name: name})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].version < out[j].version })
	return out, nil
}

// Version returns the highest applied migration version, or 0.
func (d *DB) Version(ctx context.Context) (int, error) {
	var v sql.NullInt64
	err := d.r.QueryRowContext(ctx, `SELECT MAX(version) FROM schema_migrations`).Scan(&v)
	if err != nil {
		return 0, err
	}
	return int(v.Int64), nil
}
