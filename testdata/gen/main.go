// Command gen fills a DATA_DIR with a synthetic analysis workload, so
// the §17 budget for the analysis page ("< 300 ms with 1 000 submissions
// and 200 k signature rows") can be measured on something the size of a
// year of real reports.
//
// It writes rows straight through the store's writer — no zips, no
// parser, no log files on disk. What it produces is exactly what the
// analyzer would have written: ready submissions with device and version
// spread, signatures with maintained counts, and one occurrence row per
// (signature, submission) pair.
//
//	go run ./testdata/gen -data testdata/gen/out
//	SIFT_DATA_DIR=testdata/gen/out SIFT_ADMIN_PASSWORD=x go run ./cmd/sift
//
// The output directory is git-ignored; nothing here is committed but the
// program itself.
package main

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	"log"
	"math/rand"
	"os"
	"strings"
	"time"

	"github.com/Muath-Hamad/sift/internal/files"
	"github.com/Muath-Hamad/sift/internal/store"
)

func main() {
	var (
		dir   = flag.String("data", "testdata/gen/out", "DATA_DIR to fill (created if missing)")
		subs  = flag.Int("subs", 1000, "submissions to write")
		sigs  = flag.Int("sigs", 200, "signatures per submission")
		hot   = flag.Int("hot", 1000, "signatures shared by every submission's draw")
		days  = flag.Int("days", 120, "spread uploads over this many days back from now")
		seed  = flag.Int64("seed", 1, "random seed, so a run is reproducible")
		quiet = flag.Bool("quiet", false, "print nothing on success")
	)
	flag.Parse()

	start := time.Now()
	n, err := Generate(Options{
		Dir: *dir, Submissions: *subs, SignaturesPer: *sigs, Hot: *hot, Days: *days, Seed: *seed,
	})
	if err != nil {
		log.Fatalf("gen: %v", err)
	}
	if !*quiet {
		fmt.Printf("gen: %d submissions, %d signatures, %d occurrences in %s → %s\n",
			*subs, n.Signatures, n.Occurrences, time.Since(start).Round(time.Millisecond), *dir)
	}
}

// Options describes the workload to write.
type Options struct {
	Dir           string
	Submissions   int
	SignaturesPer int
	Hot           int
	Days          int
	Seed          int64
}

// Counts is what Generate wrote.
type Counts struct {
	Signatures  int
	Occurrences int
}

var (
	devices = []struct{ Maker, Model, OS string }{
		{"Google", "Pixel 4a", "11"},
		{"Google", "Pixel 6", "12"},
		{"Samsung", "SM-G991B", "12"},
		{"Xiaomi", "Redmi Note 9", "10"},
		{"OnePlus", "IN2023", "11"},
	}
	versions = []struct {
		Name string
		Code int64
	}{
		{"5.24.7", 927}, {"5.24.6", 926}, {"5.24.5", 925}, {"5.23.9", 919},
	}
	tags = []string{
		"SignalWebSocket", "JobRunner", "AttachmentDownloadJob", "Looper", "AndroidRuntime",
		"ApplicationContext", "MessageContentProcessor", "SqlCipher", "ConversationFragment", "PushProcessMessageJob",
	}
	levels = []string{"I", "W", "E", "D", "V"}
)

// Generate writes the workload. It is one transaction so SQLite does one
// fsync rather than 400 000.
func Generate(o Options) (Counts, error) {
	var counts Counts
	if err := os.MkdirAll(o.Dir, 0o755); err != nil {
		return counts, err
	}
	dir, err := files.New(o.Dir)
	if err != nil {
		return counts, err
	}
	db, err := store.Open(dir.DBPath())
	if err != nil {
		return counts, err
	}
	defer db.Close()
	ctx := context.Background()
	if _, err := db.Migrate(ctx); err != nil {
		return counts, err
	}

	rng := rand.New(rand.NewSource(o.Seed)) //nolint:gosec // fixtures, not crypto
	tx, err := db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return counts, err
	}
	defer tx.Rollback() //nolint:errcheck

	insSub := newBatch(ctx, tx, `INSERT INTO submissions
		(id, uploaded_at, original_name, container_type, sha256, size_bytes, platform, parse_status, parsed_at,
		 manufacturer, model, os_version, app_version, app_version_code,
		 content_start, content_end, utc_offset_min, line_count, entry_count,
		 crash_count, error_count, exception_count, worst_severity) VALUES `,
		`(?, ?, ?, 'zip', ?, 3000000, 'android', 'ready', ?, ?, ?, ?, ?, ?, ?, ?, -240, 150000, 40000, ?, ?, ?, ?)`)
	insSig := newBatch(ctx, tx, `INSERT INTO signatures
		(id, hash, section, level, tag, normalized, sample, is_exception, total_count, file_count, first_seen, last_seen) VALUES `,
		`(?, ?, ?, ?, ?, ?, ?, ?, 0, 0, ?, ?)`)
	insOcc := newBatch(ctx, tx, `INSERT INTO signature_occurrences
		(signature_id, submission_id, count, first_line, app_version) VALUES `, `(?, ?, ?, ?, ?)`)
	insOcc.needs = []*batch{insSub, insSig}

	now := time.Now()
	oldest := now.AddDate(0, 0, -o.Days).UnixMilli()
	span := now.UnixMilli() - oldest

	// The shared head of the distribution: the signatures every report can
	// draw from, which is what a top list is actually about.
	hot := o.Hot
	if hot > o.SignaturesPer {
		hot = o.SignaturesPer
	}
	nextSig := int64(1)
	for i := 0; i < hot; i++ {
		if err := writeSig(insSig, nextSig, rng, oldest, span, true); err != nil {
			return counts, err
		}
		nextSig++
		counts.Signatures++
	}

	for i := 0; i < o.Submissions; i++ {
		id := files.NewULID()
		dev := devices[rng.Intn(len(devices))]
		ver := versions[rng.Intn(len(versions))]
		uploaded := oldest + rng.Int63n(span+1)
		crashes := boolInt(rng.Intn(10) == 0)
		errs := int64(rng.Intn(6))
		excs := int64(rng.Intn(12))
		worst := "low"
		switch {
		case crashes > 0:
			worst = "critical"
		case excs > 6:
			worst = "medium"
		}
		if err := insSub.add(id, uploaded, fmt.Sprintf("report-%04d.zip", i), fmt.Sprintf("%064x", i),
			uploaded, dev.Maker, dev.Model, dev.OS, ver.Name, ver.Code,
			uploaded-86_400_000, uploaded, crashes, errs, excs, worst); err != nil {
			return counts, fmt.Errorf("submission %d: %w", i, err)
		}

		// Each report draws from the hot head, then contributes its own
		// long tail — 1 000 reports × 199 new signatures is the 200 k
		// signature rows §17 sizes the page for.
		seen := make(map[int64]bool, o.SignaturesPer)
		for j := 0; j < o.SignaturesPer; j++ {
			var sig int64
			if j == 0 || rng.Intn(100) < 5 {
				// skewed towards the front of the hot pool
				u := rng.Float64()
				sig = 1 + int64(float64(hot)*u*u*u)
				if sig > int64(hot) {
					sig = int64(hot)
				}
			} else {
				if err := writeSig(insSig, nextSig, rng, oldest, span, false); err != nil {
					return counts, err
				}
				sig = nextSig
				nextSig++
				counts.Signatures++
			}
			if seen[sig] {
				continue
			}
			seen[sig] = true
			count := 1 + rng.Intn(40)
			if err := insOcc.add(sig, id, count, 100+rng.Intn(140000), ver.Name); err != nil {
				return counts, fmt.Errorf("occurrence: %w", err)
			}
			counts.Occurrences++
		}
	}
	for _, b := range []*batch{insSub, insSig, insOcc} {
		if err := b.flush(); err != nil {
			return counts, err
		}
	}

	// The counts the analyzer maintains as it writes, recomputed in one
	// grouped pass rather than incremented row by row.
	if _, err := tx.ExecContext(ctx, `UPDATE signatures SET file_count = a.files, total_count = a.total
		FROM (SELECT signature_id, COUNT(*) AS files, SUM(count) AS total FROM signature_occurrences GROUP BY signature_id) AS a
		WHERE a.signature_id = signatures.id`); err != nil {
		return counts, err
	}
	if err := tx.Commit(); err != nil {
		return counts, err
	}
	if _, err := db.Writer().ExecContext(ctx, `ANALYZE`); err != nil {
		return counts, err
	}
	return counts, nil
}

// batch turns a stream of rows into multi-row INSERTs. 400 000 single
// Execs through the driver is the slow part of this program; 200 rows per
// statement makes it about five times faster.
type batch struct {
	ctx  context.Context
	tx   *sql.Tx
	head string
	row  string
	cols int
	args []any
	rows int
	// needs are batches whose rows this one's foreign keys point at; they
	// are flushed first so a child never reaches the database before its
	// parent.
	needs []*batch
}

const batchRows = 200

func newBatch(ctx context.Context, tx *sql.Tx, head, row string) *batch {
	return &batch{ctx: ctx, tx: tx, head: head, row: row, cols: strings.Count(row, "?")}
}

func (b *batch) add(vals ...any) error {
	if len(vals) != b.cols {
		return fmt.Errorf("batch: %d values for %d placeholders", len(vals), b.cols)
	}
	b.args = append(b.args, vals...)
	b.rows++
	if b.rows >= batchRows {
		return b.flush()
	}
	return nil
}

func (b *batch) flush() error {
	for _, n := range b.needs {
		if err := n.flush(); err != nil {
			return err
		}
	}
	if b.rows == 0 {
		return nil
	}
	var sb strings.Builder
	sb.WriteString(b.head)
	for i := 0; i < b.rows; i++ {
		if i > 0 {
			sb.WriteByte(',')
		}
		sb.WriteString(b.row)
	}
	_, err := b.tx.ExecContext(b.ctx, sb.String(), b.args...)
	b.args, b.rows = b.args[:0], 0
	return err
}

func writeSig(stmt *batch, id int64, rng *rand.Rand, oldest, span int64, hot bool) error {
	tag := tags[rng.Intn(len(tags))]
	level := levels[rng.Intn(len(levels))]
	if hot {
		level = levels[rng.Intn(3)] // the shared head is I, W and E
	}
	exc := rng.Intn(20) == 0
	norm := fmt.Sprintf("[%s-<n>] Job failed with a retryable exception. Retrying in <dur>. (<job>, %s-%d)", tag, tag, id)
	sample := fmt.Sprintf("[%s-7] Job failed with a retryable exception. Retrying in 30000 ms. (JOB::%012d, %s)", tag, id, tag)
	if exc {
		norm = fmt.Sprintf("exc: org.example.%sException <- java.io.IOException @ org.thoughtcrime.securesms.jobs.%s.run", tag, tag)
		sample = "org.example." + tag + "Exception: java.io.IOException: broken pipe"
	}
	first := oldest + rng.Int63n(span+1)
	return stmt.add(id, fmt.Sprintf("%040x", id), rng.Intn(2), level, tag, norm, sample,
		boolInt(exc), first, first+rng.Int63n(86_400_000))
}

func boolInt(b bool) int64 {
	if b {
		return 1
	}
	return 0
}
