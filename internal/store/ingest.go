package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Muath-Hamad/sift/internal/parse"
)

// NewSubmission is what the ingest pipeline knows when a file arrives.
type NewSubmission struct {
	ID            string
	UploadedAt    int64
	OriginalName  string
	ContainerType string
	SHA256        string
	SizeBytes     int64
	UserMessage   string
	// FeedbackReason is the reason picked in the Android feedback form,
	// when the upload carried one (task 10.2); UserMessage still leads
	// with it.
	FeedbackReason string
	Platform       string
	Logs           []NewLog
	// Status is the row's parse_status at insert: "" is queued, for a
	// report with a log; StatusMessage is a report without one (task 13.4).
	Status string
}

// StatusMessage is the parse_status of a report that holds the tester's
// message and no log (task 13.4). Nothing parses, indexes or analyses it:
// every one of those reads only 'queued' or 'ready' rows.
const StatusMessage = "message"

// NewLog is one log inside a received upload (2i.7): its member name, or
// the upload's file name for a loose file; the hash and size of its
// decompressed text; and where it sits in log.txt.
type NewLog struct {
	Name        string
	SHA256      string
	SizeBytes   int64
	LineStart   int
	LineCount   int
	DuplicateOf string // set when the member was skipped: the submission that holds it (2.10)
}

// InsertSubmission records a freshly received upload as queued (or as
// s.Status when set), with the logs it holds.
func (d *DB) InsertSubmission(ctx context.Context, s NewSubmission) error {
	tx, err := d.w.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO submissions (id, uploaded_at, original_name, container_type, sha256, size_bytes, user_message, feedback_reason, platform, parse_status)
		VALUES (?, ?, ?, ?, ?, ?, NULLIF(?, ''), NULLIF(?, ''), ?, COALESCE(NULLIF(?, ''), 'queued'))`,
		s.ID, s.UploadedAt, s.OriginalName, s.ContainerType, s.SHA256, s.SizeBytes, s.UserMessage, s.FeedbackReason, s.Platform, s.Status); err != nil {
		return err
	}
	for i, l := range s.Logs {
		var lineStart, lineCount any = l.LineStart, l.LineCount
		if l.DuplicateOf != "" {
			lineStart, lineCount = nil, nil // a skipped member occupies no lines
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO submission_logs (submission_id, ordinal, name, sha256, size_bytes, line_start, line_count, duplicate_of)
			VALUES (?, ?, ?, ?, ?, ?, ?, NULLIF(?, ''))`,
			s.ID, i, l.Name, l.SHA256, l.SizeBytes, lineStart, lineCount, l.DuplicateOf); err != nil {
			return fmt.Errorf("submission log %q: %w", l.Name, err)
		}
	}
	return tx.Commit()
}

// SubmissionLog is one row of submission_logs: a log inside an upload,
// where it sits in log.txt, and — once 2.10 skips duplicates — which
// earlier submission already holds it.
type SubmissionLog struct {
	Ordinal     int
	Name        string
	SHA256      string
	SizeBytes   int64
	LineStart   int64
	LineCount   int64
	DuplicateOf string
}

// LogHolder is the submission that already holds a log (2.10).
type LogHolder struct {
	SubmissionID string
	Name         string
	UploadedAt   int64
}

// FindLogBySHA256 returns the earliest submission that holds a log with
// this content hash — as its whole file or as one member — ignoring
// members that were themselves skipped as duplicates.
func (d *DB) FindLogBySHA256(ctx context.Context, sha string) (LogHolder, error) {
	var h LogHolder
	err := d.r.QueryRowContext(ctx, `SELECT l.submission_id, l.name, s.uploaded_at FROM submission_logs l
		JOIN submissions s ON s.id = l.submission_id
		WHERE l.sha256 = ? AND l.duplicate_of IS NULL ORDER BY s.uploaded_at, s.id LIMIT 1`, sha).Scan(&h.SubmissionID, &h.Name, &h.UploadedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return LogHolder{}, ErrNotFound
	}
	return h, err
}

// LogsFor returns a submission's logs in upload order.
func (d *DB) LogsFor(ctx context.Context, id string) ([]SubmissionLog, error) {
	rows, err := d.r.QueryContext(ctx, `SELECT ordinal, name, sha256, size_bytes, COALESCE(line_start, 0), COALESCE(line_count, 0), COALESCE(duplicate_of, '')
		FROM submission_logs WHERE submission_id = ? ORDER BY ordinal`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SubmissionLog
	for rows.Next() {
		var l SubmissionLog
		if err := rows.Scan(&l.Ordinal, &l.Name, &l.SHA256, &l.SizeBytes, &l.LineStart, &l.LineCount, &l.DuplicateOf); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// FindBySHA256 returns the existing submission with this content hash.
func (d *DB) FindBySHA256(ctx context.Context, sha string) (id string, uploadedAt int64, err error) {
	err = d.r.QueryRowContext(ctx, `SELECT id, uploaded_at FROM submissions WHERE sha256 = ?`, sha).Scan(&id, &uploadedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, ErrNotFound
	}
	return id, uploadedAt, err
}

// SetParseStatus moves a submission between queued, parsing, ready and
// failed. parseError is stored for failed and cleared otherwise. Every
// status but parsing ends the run of attempts (task 8.11): a parse that
// finished, or a retry the admin asked for, starts the count again.
func (d *DB) SetParseStatus(ctx context.Context, id, status, parseError string) error {
	res, err := d.w.ExecContext(ctx, `UPDATE submissions SET parse_status = ?, parse_error = NULLIF(?, ''),
		parse_attempts = CASE WHEN ? = 'parsing' THEN parse_attempts ELSE 0 END WHERE id = ?`, status, parseError, status, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ErrNotFailed is RequeueFailed's answer for a submission that exists but
// is not failed: queued, parsing and ready ones have nothing to retry.
var ErrNotFailed = errors.New("submission is not failed")

// RequeueFailed puts a failed submission back in the queue with a fresh
// count of attempts (task 8.12, n4). Only failed may be retried: a retry
// of one mid-parse would start a second, concurrent parse of it. It
// returns ErrNotFound or ErrNotFailed when nothing was requeued.
func (d *DB) RequeueFailed(ctx context.Context, id string) error {
	res, err := d.w.ExecContext(ctx, `UPDATE submissions SET parse_status = 'queued', parse_error = NULL, parse_attempts = 0
		WHERE id = ? AND parse_status = 'failed'`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 1 {
		return nil
	}
	if _, _, err := d.SubmissionStatus(ctx, id); err != nil {
		return err
	}
	return ErrNotFailed
}

// Claim marks a queued submission as parsing and counts the attempt. It
// returns false when the row is not queued (someone else took it, or it
// does not exist).
func (d *DB) Claim(ctx context.Context, id string) (bool, error) {
	res, err := d.w.ExecContext(ctx, `UPDATE submissions SET parse_status = 'parsing', parse_error = NULL, parse_attempts = parse_attempts + 1
		WHERE id = ? AND parse_status = 'queued'`, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// QueuedIDs lists submissions waiting to be parsed, oldest first.
func (d *DB) QueuedIDs(ctx context.Context) ([]string, error) {
	rows, err := d.r.QueryContext(ctx, `SELECT id FROM submissions WHERE parse_status = 'queued' ORDER BY uploaded_at, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// FailInterrupted marks failed, with sentence, every submission left
// parsing by a stopped process that has already been attempted maxAttempts
// times (task 8.11): a file that kills the process on every parse must not
// be requeued forever. It returns the ids it failed; RequeueInterrupted
// then requeues the rest.
func (d *DB) FailInterrupted(ctx context.Context, maxAttempts int, sentence string) ([]string, error) {
	// the figures an earlier pass of the same parse stored go with it:
	// a failed row shows none, and stale ones read as a report (9.10, N23)
	rows, err := d.w.QueryContext(ctx, `UPDATE submissions SET parse_status = 'failed', parse_error = ?, parse_attempts = 0,
		line_count = 0, entry_count = 0, crash_count = 0, error_count = 0, exception_count = 0, worst_severity = NULL
		WHERE parse_status = 'parsing' AND parse_attempts >= ? RETURNING id`, sentence, maxAttempts)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// RequeueInterrupted puts submissions that were mid-parse when the process
// stopped back in the queue (§3 startup step 6) and returns how many.
func (d *DB) RequeueInterrupted(ctx context.Context) (int64, error) {
	res, err := d.w.ExecContext(ctx, `UPDATE submissions SET parse_status = 'queued', parse_error = NULL WHERE parse_status = 'parsing'`)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// StoreReport writes everything a parse produced for a submission, in one
// transaction, replacing whatever a previous parse left.
// Analysis counters (crashes, errors, exceptions, worst severity)
// are the analyzer's to set; they are reset here.
// It leaves parse_status alone: the pipeline marks the submission ready
// after analysis, so a reader that sees ready also sees the events.
func (d *DB) StoreReport(ctx context.Context, id string, rep *parse.Report) error {
	tx, err := d.w.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck

	for _, tbl := range []string{"sections", "kv", "jobs", "job_constraints", "job_dependencies", "metrics", "threads", "power_history", "parse_warnings"} {
		if _, err := tx.ExecContext(ctx, `DELETE FROM `+tbl+` WHERE submission_id = ?`, id); err != nil {
			return fmt.Errorf("clear %s: %w", tbl, err)
		}
	}

	for _, s := range rep.Sections {
		if _, err := tx.ExecContext(ctx, `INSERT INTO sections (submission_id, ordinal, title, body) VALUES (?, ?, ?, ?)`, id, s.Ordinal, s.Title, s.Body); err != nil {
			return fmt.Errorf("sections: %w", err)
		}
	}
	for _, k := range rep.KV {
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO kv (submission_id, section, key, value) VALUES (?, ?, ?, ?)`, id, k.Section, k.Key, k.Value); err != nil {
			return fmt.Errorf("kv: %w", err)
		}
	}
	for _, j := range rep.Jobs {
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO jobs (submission_id, job_id, factory_key, queue_key, create_time, next_run, run_attempt, max_attempts, lifespan, is_running, memory_only)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			id, j.ID, j.FactoryKey, j.QueueKey, j.CreateTime, j.NextRun, j.RunAttempt, j.MaxAttempts, j.Lifespan, b2i(j.IsRunning), b2i(j.MemoryOnly)); err != nil {
			return fmt.Errorf("jobs: %w", err)
		}
	}
	for _, c := range rep.Constraints {
		if _, err := tx.ExecContext(ctx, `INSERT INTO job_constraints (submission_id, job_id, factory_key, memory_only) VALUES (?, ?, ?, ?)`, id, c.JobID, c.FactoryKey, b2i(c.MemoryOnly)); err != nil {
			return fmt.Errorf("job_constraints: %w", err)
		}
	}
	for _, dep := range rep.Dependencies {
		if _, err := tx.ExecContext(ctx, `INSERT INTO job_dependencies (submission_id, job_id, depends_on) VALUES (?, ?, ?)`, id, dep.JobID, dep.DependsOn); err != nil {
			return fmt.Errorf("job_dependencies: %w", err)
		}
	}
	for _, m := range rep.Metrics {
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO metrics (submission_id, event, split, count, p50, p90, p99) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			id, m.Event, m.Split, nullIfZero(m.Count), m.P50, m.P90, m.P99); err != nil {
			return fmt.Errorf("metrics: %w", err)
		}
	}
	for _, t := range rep.Threads {
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO threads (submission_id, tid, name) VALUES (?, ?, ?)`, id, t.ID, t.Name); err != nil {
			return fmt.Errorf("threads: %w", err)
		}
	}
	for _, p := range rep.PowerHistory {
		if _, err := tx.ExecContext(ctx, `INSERT INTO power_history (submission_id, at, event) VALUES (?, ?, ?)`, id, p.At, p.Event); err != nil {
			return fmt.Errorf("power_history: %w", err)
		}
	}
	for _, w := range rep.Warnings {
		if _, err := tx.ExecContext(ctx, `INSERT INTO parse_warnings (submission_id, section, line, reason) VALUES (?, ?, ?, ?)`, id, w.Section, w.Line, w.Reason); err != nil {
			return fmt.Errorf("parse_warnings: %w", err)
		}
	}

	flags := "[]"
	if len(rep.Flags) > 0 {
		b, err := json.Marshal(rep.Flags)
		if err != nil {
			return err
		}
		flags = string(b)
	}
	f := rep.Fields
	_, err = tx.ExecContext(ctx, `UPDATE submissions SET
		parse_error = NULL, parsed_at = ?,
		sysinfo_time = NULLIF(?, 0), manufacturer = NULLIF(?, ''), model = NULLIF(?, ''), product = NULLIF(?, ''),
		os_version = NULLIF(?, ''), os_build = NULLIF(?, ''), app_version = NULLIF(?, ''), app_version_code = NULLIF(?, 0),
		build_variant = NULLIF(?, ''), locale = NULLIF(?, ''), days_installed = NULLIF(?, 0), first_version = NULLIF(?, 0),
		package = NULLIF(?, ''), trace_url = NULLIF(?, ''),
		content_start = NULLIF(?, 0), content_end = NULLIF(?, 0), utc_offset_min = ?,
		line_count = ?, entry_count = ?,
		crash_count = 0, error_count = 0, exception_count = 0, worst_severity = NULL,
		flags = ?
		WHERE id = ?`,
		time.Now().UnixMilli(),
		f.SysinfoTime, f.Manufacturer, f.Model, f.Product,
		f.OSVersion, f.OSBuild, f.AppVersion, f.AppVersionCode,
		f.BuildVariant, f.Locale, f.DaysInstalled, f.FirstVersion,
		f.Package, f.TraceURL,
		rep.ContentStart, rep.ContentEnd, rep.UTCOffsetMin,
		rep.LineCount, rep.EntryCount,
		flags, id)
	if err != nil {
		return fmt.Errorf("submissions: %w", err)
	}
	return tx.Commit()
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func nullIfZero(n int64) any {
	if n == 0 {
		return nil
	}
	return n
}

// IsDuplicateSHA256 reports whether an InsertSubmission error is the
// unique index on submissions.sha256 refusing a second row for the same
// log — the case two concurrent uploads of one file produce.
func IsDuplicateSHA256(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed: submissions.sha256")
}
