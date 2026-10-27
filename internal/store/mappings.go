package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// Mapping files and the retrace state of each report (task 13.1, migration
// 0013). The mapping files themselves are under DATA_DIR/mappings; the
// rows say which app version each is for.

// Mapping is one uploaded mapping.txt.
type Mapping struct {
	Version    string
	SHA256     string
	Size       int64
	Classes    int64
	Compiler   string
	FileName   string
	UploadedAt int64 // ms
	UploadedBy string
}

const mappingCols = `version, sha256, size, classes, COALESCE(compiler,''), file_name, uploaded_at, COALESCE(uploaded_by,'')`

func scanMapping(sc interface{ Scan(...any) error }) (Mapping, error) {
	var m Mapping
	err := sc.Scan(&m.Version, &m.SHA256, &m.Size, &m.Classes, &m.Compiler, &m.FileName, &m.UploadedAt, &m.UploadedBy)
	return m, err
}

// PutMapping stores the mapping for its version, replacing the one there,
// and returns the replaced file's hash ("" when the version had none).
func (d *DB) PutMapping(ctx context.Context, m Mapping) (replaced string, err error) {
	tx, err := d.w.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	err = tx.QueryRowContext(ctx, `SELECT sha256 FROM mappings WHERE version = ?`, m.Version).Scan(&replaced)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO mappings (version, sha256, size, classes, compiler, file_name, uploaded_at, uploaded_by)
		VALUES (?, ?, ?, ?, NULLIF(?, ''), ?, ?, NULLIF(?, ''))
		ON CONFLICT (version) DO UPDATE SET sha256 = excluded.sha256, size = excluded.size, classes = excluded.classes,
		  compiler = excluded.compiler, file_name = excluded.file_name, uploaded_at = excluded.uploaded_at, uploaded_by = excluded.uploaded_by`,
		m.Version, m.SHA256, m.Size, m.Classes, m.Compiler, m.FileName, m.UploadedAt, m.UploadedBy); err != nil {
		return "", err
	}
	return replaced, tx.Commit()
}

// GetMapping is the mapping for a version, or ErrNotFound.
func (d *DB) GetMapping(ctx context.Context, version string) (*Mapping, error) {
	m, err := scanMapping(d.r.QueryRowContext(ctx, `SELECT `+mappingCols+` FROM mappings WHERE version = ?`, version))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &m, nil
}

// Mappings lists every mapping, the newest upload first.
func (d *DB) Mappings(ctx context.Context) ([]Mapping, error) {
	rows, err := d.r.QueryContext(ctx, `SELECT `+mappingCols+` FROM mappings ORDER BY uploaded_at DESC, version`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Mapping
	for rows.Next() {
		m, err := scanMapping(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// DeleteMapping removes a version's mapping and returns its file's hash,
// or ErrNotFound.
func (d *DB) DeleteMapping(ctx context.Context, version string) (string, error) {
	var sha string
	err := d.w.QueryRowContext(ctx, `DELETE FROM mappings WHERE version = ? RETURNING sha256`, version).Scan(&sha)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return sha, err
}

// MappingFileInUse reports whether any version still names the file with
// this hash: the same mapping may be uploaded for two versions.
func (d *DB) MappingFileInUse(ctx context.Context, sha string) (bool, error) {
	var n int
	err := d.r.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM mappings WHERE sha256 = ?)`, sha).Scan(&n)
	return n == 1, err
}

// AppVersion is one Android app version the stored reports carry: how many
// ready reports have lines of it, and the newest upload among them.
type AppVersion struct {
	Version      string
	Reports      int
	LastUploaded int64 // ms
}

// RetraceTarget is a parsed Android report as the retrace sees it: the
// versions its lines carry and what its sidecar was last written with.
type RetraceTarget struct {
	ID         string
	UploadedAt int64
	// App is the version the report's header names: the one its LOGCAT
	// lines and prefix sections, which carry none of their own, ran.
	App      string
	Versions []string
	Retrace  *Retrace // nil when the report has never been retraced
}

// Retrace is a report's retrace state.
type Retrace struct {
	Key   string // the mappings the sidecar was written with
	State string // "done" or "failed"
	Lines int64  // lines the mappings changed
	Tags  int64  // tags the mappings named
	Error string // a sentence, when failed
	At    int64  // ms
}

// The retrace states.
const (
	RetraceDone   = "done"
	RetraceFailed = "failed"
)

// RetraceTargets lists every ready Android report, newest upload first.
func (d *DB) RetraceTargets(ctx context.Context) ([]RetraceTarget, error) {
	return d.retraceTargets(ctx, "")
}

// RetraceTargetFor is one report's target; ErrNotFound when it is not a
// ready Android report.
func (d *DB) RetraceTargetFor(ctx context.Context, id string) (*RetraceTarget, error) {
	ts, err := d.retraceTargets(ctx, id)
	if err != nil {
		return nil, err
	}
	if len(ts) == 0 {
		return nil, ErrNotFound
	}
	return &ts[0], nil
}

func (d *DB) retraceTargets(ctx context.Context, id string) ([]RetraceTarget, error) {
	q := `SELECT s.id, s.uploaded_at, COALESCE(s.app_version,''), COALESCE(s.versions,''),
		r.mapping_key, r.state, r.lines, r.tags, COALESCE(r.error,''), r.at
		FROM submissions s LEFT JOIN retraces r ON r.submission_id = s.id
		WHERE s.platform = 'android' AND s.parse_status = 'ready'`
	var args []any
	if id != "" {
		q += ` AND s.id = ?`
		args = append(args, id)
	}
	rows, err := d.r.QueryContext(ctx, q+` ORDER BY s.uploaded_at DESC, s.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RetraceTarget
	for rows.Next() {
		var t RetraceTarget
		var app, versions string
		var key, state, rerr sql.NullString
		var lines, tags, at sql.NullInt64
		if err := rows.Scan(&t.ID, &t.UploadedAt, &app, &versions, &key, &state, &lines, &tags, &rerr, &at); err != nil {
			return nil, err
		}
		t.App, t.Versions = app, versionsOf(app, versions)
		if key.Valid {
			t.Retrace = &Retrace{Key: key.String, State: state.String, Lines: lines.Int64, Tags: tags.Int64, Error: rerr.String, At: at.Int64}
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// versionsOf is every version a report carries: those its lines name, in
// the order they appear, then the header's when the lines did not name it.
// A versions column that is not JSON (written by hand, or by a release
// before 10.5) leaves the header's alone.
func versionsOf(app, versionsJSON string) []string {
	var out []string
	var vs []VersionStart
	if versionsJSON != "" && json.Unmarshal([]byte(versionsJSON), &vs) == nil {
		for _, v := range vs {
			if v.Version != "" && !slices.Contains(out, v.Version) {
				out = append(out, v.Version)
			}
		}
	}
	if app != "" && !slices.Contains(out, app) {
		out = append(out, app)
	}
	return out
}

// AndroidVersions is every version the ready Android reports carry, the
// newest upload first.
func (d *DB) AndroidVersions(ctx context.Context) ([]AppVersion, error) {
	ts, err := d.RetraceTargets(ctx)
	if err != nil {
		return nil, err
	}
	at := map[string]int{}
	var out []AppVersion
	for _, t := range ts {
		for _, v := range t.Versions {
			i, ok := at[v]
			if !ok {
				i = len(out)
				at[v] = i
				out = append(out, AppVersion{Version: v})
			}
			out[i].Reports++
			out[i].LastUploaded = max(out[i].LastUploaded, t.UploadedAt)
		}
	}
	// the newest report first; one report's versions, the newer first
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].LastUploaded != out[j].LastUploaded {
			return out[i].LastUploaded > out[j].LastUploaded
		}
		return versionAfter(out[i].Version, out[j].Version)
	})
	return out, nil
}

// versionAfter reports whether dotted version a is later than b, part by
// part, numbers by their value: 5.24.7.40 is after 5.24.7.37, 5.10 after
// 5.9. A part that is not a number compares as text.
func versionAfter(a, b string) bool {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(pa) && i < len(pb); i++ {
		if pa[i] == pb[i] {
			continue
		}
		na, ea := strconv.Atoi(pa[i])
		nb, eb := strconv.Atoi(pb[i])
		if ea == nil && eb == nil {
			return na > nb
		}
		return pa[i] > pb[i]
	}
	return len(pa) > len(pb)
}

// SetRetrace records a finished retrace and the tag names it found,
// replacing what the report had.
func (d *DB) SetRetrace(ctx context.Context, id string, r Retrace, tags map[string]string) error {
	tx, err := d.w.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO retraces (submission_id, mapping_key, state, lines, tags, error, at)
		VALUES (?, ?, ?, ?, ?, NULLIF(?, ''), ?)
		ON CONFLICT (submission_id) DO UPDATE SET mapping_key = excluded.mapping_key, state = excluded.state,
		  lines = excluded.lines, tags = excluded.tags, error = excluded.error, at = excluded.at`,
		id, r.Key, r.State, r.Lines, r.Tags, r.Error, r.At); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM mapped_tags WHERE submission_id = ?`, id); err != nil {
		return err
	}
	names := make([]string, 0, len(tags))
	for t := range tags {
		names = append(names, t)
	}
	sort.Strings(names)
	for _, t := range names {
		if _, err := tx.ExecContext(ctx, `INSERT INTO mapped_tags (submission_id, tag, name) VALUES (?, ?, ?)`, id, t, tags[t]); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ClearRetrace forgets a report's retrace: no mapping applies to it any
// more.
func (d *DB) ClearRetrace(ctx context.Context, id string) error {
	tx, err := d.w.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{`DELETE FROM retraces WHERE submission_id = ?`, `DELETE FROM mapped_tags WHERE submission_id = ?`} {
		if _, err := tx.ExecContext(ctx, q, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// RetraceFor is a report's retrace state, nil when it has none.
func (d *DB) RetraceFor(ctx context.Context, id string) (*Retrace, error) {
	var r Retrace
	err := d.r.QueryRowContext(ctx, `SELECT mapping_key, state, lines, tags, COALESCE(error,''), at FROM retraces WHERE submission_id = ?`, id).
		Scan(&r.Key, &r.State, &r.Lines, &r.Tags, &r.Error, &r.At)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// MappingKey is the key a report's retrace is written under: each version
// it carries that has a mapping, with that mapping's hash, sorted. Empty
// when no mapping applies.
func MappingKey(versions []string, shaOf map[string]string) string {
	var parts []string
	for _, v := range versions {
		if sha, ok := shaOf[v]; ok {
			parts = append(parts, v+"@"+sha)
		}
	}
	sort.Strings(parts)
	return strings.Join(parts, ",")
}
