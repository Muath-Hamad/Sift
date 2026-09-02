package store

import (
	"context"
	"path/filepath"
	"testing"
)

// every table docs/03-system-architecture.md §9 defines
var wantTables = []string{
	"submissions", "sections", "kv", "jobs", "job_constraints", "job_dependencies",
	"metrics", "threads", "power_history", "parse_warnings",
	"signatures", "signatures_fts", "signature_occurrences",
	"rules", "events", "sessions", "settings", "schema_migrations",
}

func openTemp(t *testing.T) *DB {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestMigrateIsIdempotentAndCreatesEverything(t *testing.T) {
	ctx := context.Background()
	db := openTemp(t)

	n, err := db.Migrate(ctx)
	if err != nil {
		t.Fatalf("first migrate: %v", err)
	}
	if n < 1 {
		t.Fatalf("first migrate applied %d migrations, want ≥ 1", n)
	}
	n2, err := db.Migrate(ctx)
	if err != nil {
		t.Fatalf("second migrate: %v", err)
	}
	if n2 != 0 {
		t.Fatalf("second migrate applied %d, want 0", n2)
	}
	if v, _ := db.Version(ctx); v != n {
		t.Errorf("Version() = %d, want %d", v, n)
	}

	for _, tbl := range wantTables {
		var name string
		err := db.Reader().QueryRowContext(ctx,
			`SELECT name FROM sqlite_master WHERE type='table' AND name=?`, tbl).Scan(&name)
		if err != nil {
			t.Errorf("table %s missing: %v", tbl, err)
		}
	}
}

func TestPragmasApplied(t *testing.T) {
	ctx := context.Background()
	db := openTemp(t)
	var mode string
	if err := db.Writer().QueryRowContext(ctx, `PRAGMA journal_mode`).Scan(&mode); err != nil {
		t.Fatal(err)
	}
	if mode != "wal" {
		t.Errorf("journal_mode = %q, want wal", mode)
	}
	var fk int
	if err := db.Reader().QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&fk); err != nil {
		t.Fatal(err)
	}
	if fk != 1 {
		t.Errorf("foreign_keys = %d, want 1", fk)
	}
}

func TestPlatformColumns(t *testing.T) {
	ctx := context.Background()
	db := openTemp(t)
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}

	// submissions.platform: NOT NULL DEFAULT 'android'
	var notnull int
	var dflt string
	err := db.Reader().QueryRowContext(ctx,
		`SELECT "notnull", dflt_value FROM pragma_table_info('submissions') WHERE name='platform'`).Scan(&notnull, &dflt)
	if err != nil {
		t.Fatalf("submissions.platform missing: %v", err)
	}
	if notnull != 1 || dflt != "'android'" {
		t.Errorf("submissions.platform notnull=%d default=%s, want 1 and 'android'", notnull, dflt)
	}

	// rules.platform: nullable
	err = db.Reader().QueryRowContext(ctx,
		`SELECT "notnull" FROM pragma_table_info('rules') WHERE name='platform'`).Scan(&notnull)
	if err != nil {
		t.Fatalf("rules.platform missing: %v", err)
	}
	if notnull != 0 {
		t.Errorf("rules.platform notnull=%d, want 0 (NULL = every platform)", notnull)
	}

	// os_version / os_build exist; the Android-specific names do not
	for _, col := range []string{"os_version", "os_build"} {
		var n int
		if err := db.Reader().QueryRowContext(ctx,
			`SELECT COUNT(*) FROM pragma_table_info('submissions') WHERE name=?`, col).Scan(&n); err != nil || n != 1 {
			t.Errorf("submissions.%s: count=%d err=%v", col, n, err)
		}
	}
	var n int
	_ = db.Reader().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM pragma_table_info('submissions') WHERE name IN ('android_version','android_build')`).Scan(&n)
	if n != 0 {
		t.Errorf("android_version/android_build still present; the columns are os_version/os_build")
	}
}

func TestFTS5RoundTripThroughTriggers(t *testing.T) {
	ctx := context.Background()
	db := openTemp(t)
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}

	w := db.Writer()
	_, err := w.ExecContext(ctx, `
		INSERT INTO signatures (hash, section, level, tag, normalized, sample)
		VALUES ('h1', 0, 'W', 'SignalWebSocket', '[identified] Disconnected. Reconnecting in <dur>.', '[identified] Disconnected. Reconnecting in 1000 ms.'),
		       ('h2', 0, 'I', 'MessageSender', 'Sending message <n> to <recipient> (sealed sender)', 'Sending message 1205 to RecipientId::42 (sealed sender)')`)
	if err != nil {
		t.Fatal(err)
	}

	var id int64
	var tag string
	err = db.Reader().QueryRowContext(ctx,
		`SELECT s.id, s.tag FROM signatures_fts f JOIN signatures s ON s.id = f.rowid WHERE signatures_fts MATCH 'Disconnected'`).Scan(&id, &tag)
	if err != nil {
		t.Fatalf("FTS query: %v", err)
	}
	if tag != "SignalWebSocket" {
		t.Errorf("matched tag %q, want SignalWebSocket", tag)
	}

	// update goes through the au trigger; query the normalized column only,
	// because sample (also indexed) still contains the old word
	if _, err := w.ExecContext(ctx, `UPDATE signatures SET normalized='Reconnecting <dur>' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	var cnt int
	if err := db.Reader().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM signatures_fts WHERE signatures_fts MATCH 'normalized:Disconnected'`).Scan(&cnt); err != nil {
		t.Fatal(err)
	}
	if cnt != 0 {
		t.Errorf("after update, 'Disconnected' still matches %d rows; the au trigger did not fire", cnt)
	}

	// delete goes through the ad trigger
	if _, err := w.ExecContext(ctx, `DELETE FROM signatures WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	if err := db.Reader().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM signatures_fts WHERE signatures_fts MATCH 'Reconnecting'`).Scan(&cnt); err != nil {
		t.Fatal(err)
	}
	if cnt != 0 {
		t.Errorf("after delete, %d FTS rows remain; the ad trigger did not fire", cnt)
	}
}

func TestForeignKeyCascade(t *testing.T) {
	ctx := context.Background()
	db := openTemp(t)
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	w := db.Writer()
	if _, err := w.ExecContext(ctx, `
		INSERT INTO submissions (id, uploaded_at, original_name, container_type, sha256, size_bytes, parse_status)
		VALUES ('01SUB', 0, 'a.zip', 'zip', 'abc', 1, 'queued')`); err != nil {
		t.Fatal(err)
	}
	if _, err := w.ExecContext(ctx, `INSERT INTO threads (submission_id, tid, name) VALUES ('01SUB', 1, 'main')`); err != nil {
		t.Fatal(err)
	}
	if _, err := w.ExecContext(ctx, `DELETE FROM submissions WHERE id='01SUB'`); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.Reader().QueryRowContext(ctx, `SELECT COUNT(*) FROM threads`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("threads rows after cascade delete = %d, want 0 (foreign_keys pragma not on?)", n)
	}
}
