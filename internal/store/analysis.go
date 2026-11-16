package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"time"
)

// Rule is one row of the rules table (§8.3). Platform "" means every
// platform (NULL in the table); HasStack nil means either.
type Rule struct {
	ID                 int64
	Name               string
	Kind               string
	Scope              string
	Platform           string
	LevelIn            string
	TagRegex           string
	MsgRegex           string
	MsgExcludeRegex    string // messages the rule never fires on (task 10.4)
	HasStack           *bool
	MatchContinuations bool
	MinCount           int
	Severity           string
	Enabled            bool
	Builtin            bool
	CreatedAt          int64
	UpdatedAt          int64
}

const ruleCols = `id, name, kind, scope, COALESCE(platform,''), level_in, COALESCE(tag_regex,''), COALESCE(msg_regex,''),
	has_stack, match_continuations, min_count, severity, enabled, builtin, created_at, updated_at,
	COALESCE(msg_exclude_regex,'')`

func scanRule(row interface{ Scan(...any) error }) (Rule, error) {
	var r Rule
	var hs sql.NullInt64
	var mc, en, bi int
	if err := row.Scan(&r.ID, &r.Name, &r.Kind, &r.Scope, &r.Platform, &r.LevelIn, &r.TagRegex, &r.MsgRegex,
		&hs, &mc, &r.MinCount, &r.Severity, &en, &bi, &r.CreatedAt, &r.UpdatedAt, &r.MsgExcludeRegex); err != nil {
		return r, err
	}
	if hs.Valid {
		v := hs.Int64 != 0
		r.HasStack = &v
	}
	r.MatchContinuations, r.Enabled, r.Builtin = mc != 0, en != 0, bi != 0
	return r, nil
}

// Rules returns every rule, built-ins first, in id order.
func (d *DB) Rules(ctx context.Context) ([]Rule, error) {
	return d.queryRules(ctx, `SELECT `+ruleCols+` FROM rules ORDER BY builtin DESC, id`)
}

// RulesFor returns the rules that apply to a platform: its own and the
// platform-neutral ones (task 5.3). An Android rule never reaches an iOS
// log this way, and the reverse.
func (d *DB) RulesFor(ctx context.Context, platform string) ([]Rule, error) {
	return d.queryRules(ctx, `SELECT `+ruleCols+` FROM rules WHERE platform IS NULL OR platform = ? ORDER BY builtin DESC, id`, platform)
}

// GetRule loads one rule.
func (d *DB) GetRule(ctx context.Context, id int64) (*Rule, error) {
	r, err := scanRule(d.r.QueryRowContext(ctx, `SELECT `+ruleCols+` FROM rules WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func (d *DB) queryRules(ctx context.Context, q string, args ...any) ([]Rule, error) {
	rows, err := d.r.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Rule
	for rows.Next() {
		r, err := scanRule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// InsertRule adds a rule and returns its id. Validation is the analyzer's
// job (analyze.Validate); the store writes what it is given.
func (d *DB) InsertRule(ctx context.Context, r Rule) (int64, error) {
	now := time.Now().UnixMilli()
	res, err := d.w.ExecContext(ctx, `INSERT INTO rules (name, kind, scope, platform, level_in, tag_regex, msg_regex, msg_exclude_regex, has_stack,
		match_continuations, min_count, severity, enabled, builtin, created_at, updated_at)
		VALUES (?, ?, ?, NULLIF(?, ''), ?, NULLIF(?, ''), NULLIF(?, ''), NULLIF(?, ''), ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.Name, r.Kind, r.Scope, r.Platform, r.LevelIn, r.TagRegex, r.MsgRegex, r.MsgExcludeRegex, nullBool(r.HasStack),
		b2i(r.MatchContinuations), max(r.MinCount, 1), r.Severity, b2i(r.Enabled), b2i(r.Builtin), now, now)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func nullBool(b *bool) any {
	if b == nil {
		return nil
	}
	return b2i(*b)
}

// SeedRules writes the built-in rules that are not in the table yet,
// matched by name among the built-ins, and returns how many it wrote. A
// first start writes them all; a start after a release that added
// built-ins (5.3i's iOS rows) writes only the new ones; every other start
// writes nothing, and a built-in the admin switched off stays off.
func (d *DB) SeedRules(ctx context.Context, rules []Rule) (int, error) {
	n := 0
	for _, r := range rules {
		var have int
		if err := d.r.QueryRowContext(ctx, `SELECT COUNT(*) FROM rules WHERE builtin = 1 AND name = ?`, r.Name).Scan(&have); err != nil {
			return n, err
		}
		if have > 0 {
			if err := d.refreshBuiltin(ctx, r); err != nil {
				return n, fmt.Errorf("refresh rule %q: %w", r.Name, err)
			}
			continue
		}
		r.Builtin = true
		if _, err := d.InsertRule(ctx, r); err != nil {
			return n, fmt.Errorf("seed rule %q: %w", r.Name, err)
		}
		n++
	}
	return n, nil
}

// refreshBuiltin brings a built-in already in the table to the release's
// definition (task 10.4). A built-in is the product's, not the admin's —
// they may turn one off, never rewrite it — so a release that changes
// one reaches an install that has it; whether it is on stays as the admin
// left it. The events already recorded change at the next rescan, and the
// log says so.
func (d *DB) refreshBuiltin(ctx context.Context, r Rule) error {
	res, err := d.w.ExecContext(ctx, `UPDATE rules SET kind = ?, scope = ?, platform = NULLIF(?, ''), level_in = ?,
		tag_regex = NULLIF(?, ''), msg_regex = NULLIF(?, ''), msg_exclude_regex = NULLIF(?, ''), has_stack = ?,
		match_continuations = ?, min_count = ?, severity = ?, updated_at = ?
		WHERE builtin = 1 AND name = ? AND (kind IS NOT ? OR scope IS NOT ? OR platform IS NOT NULLIF(?, '') OR level_in IS NOT ?
			OR tag_regex IS NOT NULLIF(?, '') OR msg_regex IS NOT NULLIF(?, '') OR msg_exclude_regex IS NOT NULLIF(?, '')
			OR has_stack IS NOT ? OR match_continuations IS NOT ? OR min_count IS NOT ? OR severity IS NOT ?)`,
		r.Kind, r.Scope, r.Platform, r.LevelIn, r.TagRegex, r.MsgRegex, r.MsgExcludeRegex, nullBool(r.HasStack),
		b2i(r.MatchContinuations), max(r.MinCount, 1), r.Severity, time.Now().UnixMilli(),
		r.Name, r.Kind, r.Scope, r.Platform, r.LevelIn, r.TagRegex, r.MsgRegex, r.MsgExcludeRegex, nullBool(r.HasStack),
		b2i(r.MatchContinuations), max(r.MinCount, 1), r.Severity)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		slog.Info("a built-in rule changed with this release; Rescan all applies it to the reports already on file", "rule", r.Name)
	}
	return nil
}

// SetRuleEnabled toggles a rule.
func (d *DB) SetRuleEnabled(ctx context.Context, id int64, enabled bool) error {
	res, err := d.w.ExecContext(ctx, `UPDATE rules SET enabled = ?, updated_at = ? WHERE id = ?`, b2i(enabled), time.Now().UnixMilli(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ErrBuiltinRule is what a write to a built-in rule returns. The
// §8.2 detectors are the product's own; the admin may turn one off or
// clone it, never rewrite or remove it.
var ErrBuiltinRule = errors.New("built-in rule")

// UpdateRule rewrites a custom rule in place. Validation is the
// analyzer's job (analyze.Validate); the store writes what it is given,
// and refuses a built-in with ErrBuiltinRule.
func (d *DB) UpdateRule(ctx context.Context, r Rule) error {
	res, err := d.w.ExecContext(ctx, `UPDATE rules SET
		name = ?, kind = ?, scope = ?, platform = NULLIF(?, ''), level_in = ?,
		tag_regex = NULLIF(?, ''), msg_regex = NULLIF(?, ''), msg_exclude_regex = NULLIF(?, ''), has_stack = ?,
		match_continuations = ?, min_count = ?, severity = ?, enabled = ?, updated_at = ?
		WHERE id = ? AND builtin = 0`,
		r.Name, r.Kind, r.Scope, r.Platform, r.LevelIn, r.TagRegex, r.MsgRegex, r.MsgExcludeRegex, nullBool(r.HasStack),
		b2i(r.MatchContinuations), max(r.MinCount, 1), r.Severity, b2i(r.Enabled), time.Now().UnixMilli(), r.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return d.ruleRefusal(ctx, r.ID)
	}
	return nil
}

// DeleteRule removes a custom rule and the events it raised (task 8.12,
// n3): left behind with a null rule_id they showed as `rule ""` and kept
// counting until the next rescan. The counters of every submission that
// held one are recomputed from the events that remain, in the same
// transaction. Built-ins are refused with ErrBuiltinRule.
func (d *DB) DeleteRule(ctx context.Context, id int64) error {
	tx, err := d.w.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	// the events go first, while they still name the rule; a refused
	// delete rolls them back
	rows, err := tx.QueryContext(ctx, `DELETE FROM events WHERE rule_id = ? AND EXISTS (SELECT 1 FROM rules WHERE id = ? AND builtin = 0)
		RETURNING submission_id`, id, id)
	if err != nil {
		return err
	}
	var subs []string
	seen := map[string]bool{}
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			rows.Close()
			return err
		}
		if !seen[s] {
			seen[s] = true
			subs = append(subs, s)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM rules WHERE id = ? AND builtin = 0`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return d.ruleRefusal(ctx, id)
	}
	for _, s := range subs {
		if err := recountEvents(ctx, tx, s); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// recountEvents sets a submission's crash, error and exception counts and
// its worst severity from the events it holds, the way the analyzer counts
// them when it writes them (analyze.run.result).
func recountEvents(ctx context.Context, tx *sql.Tx, id string) error {
	_, err := tx.ExecContext(ctx, `UPDATE submissions SET
		crash_count     = (SELECT COUNT(*) FROM events WHERE submission_id = ?1 AND kind IN ('crash', 'anr')),
		error_count     = (SELECT COUNT(*) FROM events WHERE submission_id = ?1 AND kind = 'error'),
		exception_count = (SELECT COUNT(*) FROM events WHERE submission_id = ?1 AND kind = 'exception'),
		worst_severity  = (SELECT severity FROM events WHERE submission_id = ?1 AND severity IN ('critical', 'high', 'medium', 'low')
		                   ORDER BY CASE severity WHEN 'critical' THEN 4 WHEN 'high' THEN 3 WHEN 'medium' THEN 2 ELSE 1 END DESC LIMIT 1)
		WHERE id = ?1`, id)
	if err != nil {
		return fmt.Errorf("recount events: %w", err)
	}
	return nil
}

// ruleRefusal says why a write that named an id changed nothing.
func (d *DB) ruleRefusal(ctx context.Context, id int64) error {
	var builtin int
	err := d.r.QueryRowContext(ctx, `SELECT builtin FROM rules WHERE id = ?`, id).Scan(&builtin)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return ErrNotFound
	case err != nil:
		return err
	case builtin != 0:
		return ErrBuiltinRule
	}
	return ErrNotFound
}

// CloneRule copies a rule as an editable custom one: "Copy of <name>",
// the same predicates and platform, enabled, builtin = 0.
func (d *DB) CloneRule(ctx context.Context, id int64) (int64, error) {
	r, err := d.GetRule(ctx, id)
	if err != nil {
		return 0, err
	}
	c := *r
	c.Name, c.Builtin, c.Enabled = "Copy of "+r.Name, false, true
	return d.InsertRule(ctx, c)
}

// SignatureOcc is one signature as seen in one submission (§8.1).
type SignatureOcc struct {
	Hash        string
	Section     int
	Level       string
	Tag         string
	Normalized  string
	Sample      string
	IsException bool
	Count       int
	FirstLine   int
	FirstSeen   int64 // ms; 0 = unknown
	LastSeen    int64
	AppVersion  string
}

// NewEvent is an event to write; SigHash links it to a signature in the
// same Analysis. A zero LineStart means the event is not on a body line
// (a prefix-section rule).
type NewEvent struct {
	RuleID    int64
	Kind      string
	Severity  string
	Section   int
	LineStart int
	LineEnd   int
	TSMs      int64
	SigHash   string
	Summary   string
}

// Analysis is what one pass over a submission produces (§8).
type Analysis struct {
	Signatures []SignatureOcc
	Events     []NewEvent
	// TagNames maps a short obfuscated tag to the source file the log's
	// stack frames name for it (task 10.3).
	TagNames map[string]string
	// Versions are the app versions the log's lines carry (task 10.5).
	Versions       []VersionStart
	CrashCount     int
	ErrorCount     int
	ExceptionCount int
	WorstSeverity  string
}

// WriteAnalysis replaces a submission's occurrences, events and counters
// in one transaction. The global signature counts give back what the old
// pass contributed and take what the new one does, so a rescan with no
// rule changes leaves them as they were (5.4 acceptance).
func (d *DB) WriteAnalysis(ctx context.Context, id string, a *Analysis) error {
	tx, err := d.w.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	if err := clearAnalysis(ctx, tx, id); err != nil {
		return err
	}

	upsert, err := tx.PrepareContext(ctx, `INSERT INTO signatures
		(hash, section, level, tag, normalized, sample, is_exception, total_count, file_count, first_seen, last_seen)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, 1, NULLIF(?, 0), NULLIF(?, 0))
		ON CONFLICT(hash) DO UPDATE SET
			total_count = total_count + excluded.total_count,
			file_count  = file_count + 1,
			first_seen  = CASE WHEN first_seen IS NULL THEN excluded.first_seen
			                   WHEN excluded.first_seen IS NULL THEN first_seen
			                   ELSE min(first_seen, excluded.first_seen) END,
			last_seen   = CASE WHEN last_seen IS NULL THEN excluded.last_seen
			                   WHEN excluded.last_seen IS NULL THEN last_seen
			                   ELSE max(last_seen, excluded.last_seen) END
		RETURNING id`)
	if err != nil {
		return err
	}
	defer upsert.Close()
	occ, err := tx.PrepareContext(ctx, `INSERT INTO signature_occurrences (signature_id, submission_id, count, first_line, app_version)
		VALUES (?, ?, ?, ?, NULLIF(?, ''))`)
	if err != nil {
		return err
	}
	defer occ.Close()
	ids := make(map[string]int64, len(a.Signatures))
	for _, s := range a.Signatures {
		var sid int64
		if err := upsert.QueryRowContext(ctx, s.Hash, s.Section, s.Level, s.Tag, s.Normalized, s.Sample, b2i(s.IsException),
			s.Count, s.FirstSeen, s.LastSeen).Scan(&sid); err != nil {
			return fmt.Errorf("signature %s: %w", s.Hash, err)
		}
		ids[s.Hash] = sid
		if _, err := occ.ExecContext(ctx, sid, id, s.Count, s.FirstLine, s.AppVersion); err != nil {
			return fmt.Errorf("occurrence: %w", err)
		}
	}

	ev, err := tx.PrepareContext(ctx, `INSERT INTO events (submission_id, rule_id, kind, severity, section, line_start, line_end, ts_ms, signature_id, summary)
		VALUES (?, NULLIF(?, 0), ?, ?, ?, ?, ?, NULLIF(?, 0), NULLIF(?, 0), ?)`)
	if err != nil {
		return err
	}
	defer ev.Close()
	for _, e := range a.Events {
		if _, err := ev.ExecContext(ctx, id, e.RuleID, e.Kind, e.Severity, e.Section, e.LineStart, e.LineEnd, e.TSMs, ids[e.SigHash], e.Summary); err != nil {
			return fmt.Errorf("event: %w", err)
		}
	}
	tags := make([]string, 0, len(a.TagNames))
	for t := range a.TagNames {
		tags = append(tags, t)
	}
	sort.Strings(tags)
	for _, t := range tags {
		if _, err := tx.ExecContext(ctx, `INSERT INTO tag_names (submission_id, tag, name) VALUES (?, ?, ?)`, id, t, a.TagNames[t]); err != nil {
			return fmt.Errorf("tag name: %w", err)
		}
	}
	var versions any // NULL when the log carries none
	if len(a.Versions) > 0 {
		b, err := json.Marshal(a.Versions)
		if err != nil {
			return err
		}
		versions = string(b)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE submissions SET crash_count = ?, error_count = ?, exception_count = ?, worst_severity = NULLIF(?, ''), versions = ? WHERE id = ?`,
		a.CrashCount, a.ErrorCount, a.ExceptionCount, a.WorstSeverity, versions, id); err != nil {
		return fmt.Errorf("counters: %w", err)
	}
	return tx.Commit()
}

// clearAnalysis removes a submission's analysis rows and gives back its
// share of the global signature counts. Signature rows are never deleted
// here, even at zero: their ids are in URLs and their mute state is the
// admin's knowledge. Housekeeping (7.3) prunes rows nothing references.
func clearAnalysis(ctx context.Context, tx *sql.Tx, id string) error {
	steps := []string{
		`UPDATE signatures SET total_count = total_count - o.count, file_count = file_count - 1
		   FROM signature_occurrences AS o WHERE o.signature_id = signatures.id AND o.submission_id = ?`,
		`DELETE FROM signature_occurrences WHERE submission_id = ?`,
		`DELETE FROM events WHERE submission_id = ?`,
		`DELETE FROM tag_names WHERE submission_id = ?`,
	}
	for _, q := range steps {
		if _, err := tx.ExecContext(ctx, q, id); err != nil {
			return fmt.Errorf("clear analysis: %w", err)
		}
	}
	return nil
}

// TagNamesFor is what a submission's short tags stand for, tag → name:
// the name a mapping gives it (task 13.1), else the one its stack frames
// taught the analysis (task 10.3); nil when nothing names any.
func (d *DB) TagNamesFor(ctx context.Context, id string) (map[string]string, error) {
	rows, err := d.r.QueryContext(ctx, `SELECT tag, name FROM tag_names_all WHERE submission_id = ?`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out map[string]string
	for rows.Next() {
		var tag, name string
		if err := rows.Scan(&tag, &name); err != nil {
			return nil, err
		}
		if out == nil {
			out = map[string]string{}
		}
		out[tag] = name
	}
	return out, rows.Err()
}

// ReadyIDs lists parsed submissions, newest first, for rescan-all.
func (d *DB) ReadyIDs(ctx context.Context) ([]string, error) {
	rows, err := d.r.QueryContext(ctx, `SELECT id FROM submissions WHERE parse_status = 'ready' ORDER BY uploaded_at DESC`)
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

// Counts is what the settings page (§7.7) says the database holds.
type Counts struct {
	Submissions  int64
	Signatures   int64
	Events       int64
	BuiltinRules int64
	CustomRules  int64
}

// Counts totals the rows the settings page shows, in one round trip.
func (d *DB) Counts(ctx context.Context) (Counts, error) {
	var c Counts
	err := d.r.QueryRowContext(ctx, `SELECT
		(SELECT COUNT(*) FROM submissions),
		(SELECT COUNT(*) FROM signatures),
		(SELECT COUNT(*) FROM events),
		(SELECT COUNT(*) FROM rules WHERE builtin = 1),
		(SELECT COUNT(*) FROM rules WHERE builtin = 0)`).
		Scan(&c.Submissions, &c.Signatures, &c.Events, &c.BuiltinRules, &c.CustomRules)
	return c, err
}

// QueueCounts reports how many submissions are queued and parsing, for
// the jobs fragment. SUM over no rows is NULL, and a fresh install has
// no rows: the rules page's "Apply to existing submissions" is reachable
// before anything has ever been uploaded, so both sums are coalesced.
func (d *DB) QueueCounts(ctx context.Context) (queued, parsing int, err error) {
	err = d.r.QueryRowContext(ctx, `SELECT
		COALESCE(SUM(CASE WHEN parse_status = 'queued' THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN parse_status = 'parsing' THEN 1 ELSE 0 END), 0) FROM submissions`).Scan(&queued, &parsing)
	return queued, parsing, err
}
