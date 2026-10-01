package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

// ErrNotFound is returned when a row does not exist.
var ErrNotFound = errors.New("not found")

// Submission is one row of the submissions table.
type Submission struct {
	ID            string
	UploadedAt    int64
	OriginalName  string
	ContainerType string
	SHA256        string
	SizeBytes     int64
	UserMessage   string
	Platform      string
	ParseStatus   string
	// FeedbackReason is the reason picked in the Android feedback form
	// (task 10.2), empty when the report had none.
	FeedbackReason string
	// Versions are the app versions the log's lines carry, each with the
	// first line it wrote, in the order they first appear (task 10.5).
	Versions   []VersionStart
	ParseError string
	ParsedAt   int64

	SysinfoTime    int64
	Manufacturer   string
	Model          string
	Product        string
	OSVersion      string
	OSBuild        string
	AppVersion     string
	AppVersionCode int64
	BuildVariant   string
	Locale         string
	DaysInstalled  int64
	FirstVersion   int64
	Package        string
	TraceURL       string

	ContentStart   int64
	ContentEnd     int64
	UTCOffsetMin   int64
	LineCount      int64
	EntryCount     int64
	CrashCount     int64
	ErrorCount     int64
	ExceptionCount int64
	WorstSeverity  string
	Flags          []string

	// Review is the report's review (task 11.5), nil when it is new; the
	// list fills it, GetSubmission leaves it to ReviewFor.
	Review *Review
	// New says whether the report is new to the list's reader (11.13):
	// "unopened" (they never opened it), "changed" (someone else changed
	// its review since they last did), or "".
	New string
}

// VersionStart is one app version a log carries: where its lines start
// in the file and the (naive) time of the first of them (task 10.5).
type VersionStart struct {
	Version string `json:"v"`
	Line    int64  `json:"line"`
	TSMs    int64  `json:"ts,omitempty"`
}

const submissionCols = `id, uploaded_at, original_name, container_type, sha256, size_bytes,
	COALESCE(user_message,''), platform, parse_status, COALESCE(parse_error,''), COALESCE(parsed_at,0),
	COALESCE(sysinfo_time,0), COALESCE(manufacturer,''), COALESCE(model,''), COALESCE(product,''),
	COALESCE(os_version,''), COALESCE(os_build,''), COALESCE(app_version,''), COALESCE(app_version_code,0),
	COALESCE(build_variant,''), COALESCE(locale,''), COALESCE(days_installed,0), COALESCE(first_version,0),
	COALESCE(package,''), COALESCE(trace_url,''),
	COALESCE(content_start,0), COALESCE(content_end,0), COALESCE(utc_offset_min,0),
	line_count, entry_count, crash_count, error_count, exception_count, COALESCE(worst_severity,''), flags,
	COALESCE(feedback_reason,''), COALESCE(versions,'')`

func scanSubmission(row interface{ Scan(...any) error }) (*Submission, error) {
	var s Submission
	var flags, versions string
	err := row.Scan(
		&s.ID, &s.UploadedAt, &s.OriginalName, &s.ContainerType, &s.SHA256, &s.SizeBytes,
		&s.UserMessage, &s.Platform, &s.ParseStatus, &s.ParseError, &s.ParsedAt,
		&s.SysinfoTime, &s.Manufacturer, &s.Model, &s.Product,
		&s.OSVersion, &s.OSBuild, &s.AppVersion, &s.AppVersionCode,
		&s.BuildVariant, &s.Locale, &s.DaysInstalled, &s.FirstVersion,
		&s.Package, &s.TraceURL,
		&s.ContentStart, &s.ContentEnd, &s.UTCOffsetMin,
		&s.LineCount, &s.EntryCount, &s.CrashCount, &s.ErrorCount, &s.ExceptionCount, &s.WorstSeverity, &flags,
		&s.FeedbackReason, &versions,
	)
	if err != nil {
		return nil, err
	}
	if versions != "" {
		if err := json.Unmarshal([]byte(versions), &s.Versions); err != nil {
			return nil, fmt.Errorf("submission %s: versions column is not a JSON array: %w", s.ID, err)
		}
	}
	if flags != "" && flags != "[]" {
		if err := json.Unmarshal([]byte(flags), &s.Flags); err != nil {
			return nil, fmt.Errorf("submission %s: flags column is not a JSON array: %w", s.ID, err)
		}
	}
	return &s, nil
}

// GetSubmission returns one submission or ErrNotFound.
func (d *DB) GetSubmission(ctx context.Context, id string) (*Submission, error) {
	s, err := scanSubmission(d.r.QueryRowContext(ctx, `SELECT `+submissionCols+` FROM submissions WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return s, err
}

// Section is one raw prefix section.
type Section struct {
	Ordinal int
	Title   string
	Body    string
}

// SectionsFor returns a submission's raw sections in file order.
func (d *DB) SectionsFor(ctx context.Context, id string) ([]Section, error) {
	rows, err := d.r.QueryContext(ctx, `SELECT ordinal, title, body FROM sections WHERE submission_id = ? ORDER BY ordinal`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Section
	for rows.Next() {
		var s Section
		if err := rows.Scan(&s.Ordinal, &s.Title, &s.Body); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// KV is one key/value row.
type KV struct {
	Section string
	Key     string
	Value   string
}

// KVFor returns a submission's key/value rows, ordered by section then
// insertion (rowid), so a section's keys come back in file order.
func (d *DB) KVFor(ctx context.Context, id string) ([]KV, error) {
	rows, err := d.r.QueryContext(ctx, `SELECT section, key, COALESCE(value,'') FROM kv WHERE submission_id = ? ORDER BY section, rowid`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []KV
	for rows.Next() {
		var k KV
		if err := rows.Scan(&k.Section, &k.Key, &k.Value); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// Job is one row of the JOBS section with its constraints attached.
type Job struct {
	JobID       string
	FactoryKey  string
	QueueKey    string
	CreateTime  int64
	NextRun     int64
	RunAttempt  int64
	MaxAttempts int64
	Lifespan    int64
	IsRunning   bool
	MemoryOnly  bool
	Constraints []JobConstraint
	DependsOn   []string
}

// JobConstraint is one constraint on a job.
type JobConstraint struct {
	FactoryKey string
	MemoryOnly bool
}

// JobsFor returns a submission's jobs with constraints and dependencies.
func (d *DB) JobsFor(ctx context.Context, id string) ([]Job, error) {
	rows, err := d.r.QueryContext(ctx, `SELECT job_id, COALESCE(factory_key,''), COALESCE(queue_key,''),
		COALESCE(create_time,0), COALESCE(next_run,0), COALESCE(run_attempt,0), COALESCE(max_attempts,0),
		COALESCE(lifespan,0), COALESCE(is_running,0), COALESCE(memory_only,0)
		FROM jobs WHERE submission_id = ? ORDER BY rowid`, id)
	if err != nil {
		return nil, err
	}
	var out []Job
	index := map[string]int{}
	for rows.Next() {
		var j Job
		var running, memOnly int
		if err := rows.Scan(&j.JobID, &j.FactoryKey, &j.QueueKey, &j.CreateTime, &j.NextRun, &j.RunAttempt, &j.MaxAttempts, &j.Lifespan, &running, &memOnly); err != nil {
			rows.Close()
			return nil, err
		}
		j.IsRunning, j.MemoryOnly = running != 0, memOnly != 0
		index[j.JobID] = len(out)
		out = append(out, j)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	crows, err := d.r.QueryContext(ctx, `SELECT job_id, COALESCE(factory_key,''), COALESCE(memory_only,0) FROM job_constraints WHERE submission_id = ? ORDER BY rowid`, id)
	if err != nil {
		return nil, err
	}
	for crows.Next() {
		var jobID, fk string
		var mem int
		if err := crows.Scan(&jobID, &fk, &mem); err != nil {
			crows.Close()
			return nil, err
		}
		if i, ok := index[jobID]; ok {
			out[i].Constraints = append(out[i].Constraints, JobConstraint{FactoryKey: fk, MemoryOnly: mem != 0})
		}
	}
	crows.Close()
	if err := crows.Err(); err != nil {
		return nil, err
	}

	drows, err := d.r.QueryContext(ctx, `SELECT job_id, depends_on FROM job_dependencies WHERE submission_id = ? ORDER BY rowid`, id)
	if err != nil {
		return nil, err
	}
	defer drows.Close()
	for drows.Next() {
		var jobID, dep string
		if err := drows.Scan(&jobID, &dep); err != nil {
			return nil, err
		}
		if i, ok := index[jobID]; ok {
			out[i].DependsOn = append(out[i].DependsOn, dep)
		}
	}
	return out, drows.Err()
}

// Metric is one row of the metrics tree; Split "" is the event-level row.
type Metric struct {
	Event string
	Split string
	Count int64
	P50   int64
	P90   int64
	P99   int64
}

// MetricsFor returns a submission's metrics, event rows before their splits.
func (d *DB) MetricsFor(ctx context.Context, id string) ([]Metric, error) {
	rows, err := d.r.QueryContext(ctx, `SELECT event, split, COALESCE(count,0), COALESCE(p50,0), COALESCE(p90,0), COALESCE(p99,0)
		FROM metrics WHERE submission_id = ? ORDER BY event, split <> '', rowid`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Metric
	for rows.Next() {
		var m Metric
		if err := rows.Scan(&m.Event, &m.Split, &m.Count, &m.P50, &m.P90, &m.P99); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// Thread maps a thread id to its name.
type Thread struct {
	TID  int64
	Name string
}

// ThreadsFor returns a submission's threads by id.
func (d *DB) ThreadsFor(ctx context.Context, id string) ([]Thread, error) {
	rows, err := d.r.QueryContext(ctx, `SELECT tid, name FROM threads WHERE submission_id = ? ORDER BY tid`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Thread
	for rows.Next() {
		var t Thread
		if err := rows.Scan(&t.TID, &t.Name); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// Warning is one parse warning.
type Warning struct {
	Section string
	Line    int64
	Reason  string
}

// WarningsFor returns a submission's parse warnings in order.
func (d *DB) WarningsFor(ctx context.Context, id string) ([]Warning, error) {
	rows, err := d.r.QueryContext(ctx, `SELECT COALESCE(section,''), COALESCE(line,0), reason FROM parse_warnings WHERE submission_id = ? ORDER BY rowid`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Warning
	for rows.Next() {
		var w Warning
		if err := rows.Scan(&w.Section, &w.Line, &w.Reason); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}
