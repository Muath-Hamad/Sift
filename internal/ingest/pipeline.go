package ingest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/Muath-Hamad/sift/internal/files"
	"github.com/Muath-Hamad/sift/internal/parse"
	"github.com/Muath-Hamad/sift/internal/store"
)

// Pipeline turns uploads into parsed submissions (docs/03-system-architecture.md
// §3 and §5): Receive stages a file, extracts and hashes it, rejects
// duplicates, files it under DATA_DIR/files/<id>/ and queues it; N workers
// parse queued submissions into a sidecar index and database rows. The
// queue is durable — parse_status in the database — and the channel is
// only a wake-up.
type Pipeline struct {
	DB       *store.DB
	Files    *files.Dir
	Registry *parse.Registry
	Limits   Limits
	// MaxUpload caps one uploaded file in bytes.
	MaxUpload int64
	Workers   int
	// Analyzer runs after every successful parse and on rescan (§8). nil
	// skips analysis, which tests without rules rely on.
	Analyzer Analyzer

	wake       chan string
	rescanQ    chan string
	rescanMu   sync.Mutex
	rescanning map[string]bool // queued or running a rescan
	retraceQ   chan string
	retraceMu  sync.Mutex
	retracing  map[string]bool // queued or running a retrace (task 13.1)
	wg         sync.WaitGroup
	stop       context.CancelFunc
	// Hooks for tests: called after a job finishes, with its id and status.
	onDone func(id, status string)
}

// New wires a pipeline. Start must be called before Receive.
func New(db *store.DB, dir *files.Dir, reg *parse.Registry, workers int, maxUpload int64, lim Limits) *Pipeline {
	if workers < 1 {
		workers = 1
	}
	return &Pipeline{DB: db, Files: dir, Registry: reg, Limits: lim, MaxUpload: maxUpload, Workers: workers, wake: make(chan string, 1024), rescanQ: make(chan string, 4096), rescanning: map[string]bool{},
		retraceQ: make(chan string, 4096), retracing: map[string]bool{}}
}

// Start requeues anything left mid-parse by a previous process, then runs
// the workers until Stop.
func (p *Pipeline) Start(ctx context.Context) error {
	ctx, p.stop = context.WithCancel(ctx)
	// a submission a stopped process was parsing is requeued — unless it
	// has stopped the process every time it was tried (task 8.11)
	failed, err := p.DB.FailInterrupted(ctx, MaxParseAttempts, msgCrashLoop)
	if err != nil {
		return fmt.Errorf("fail repeatedly interrupted submissions: %w", err)
	}
	for _, id := range failed {
		slog.Error("gave up on a submission that interrupted every parse", "id", id, "attempts", MaxParseAttempts)
	}
	if n, err := p.SweepOrphans(ctx); err != nil {
		slog.Warn("could not sweep submission directories without a row", "err", err)
	} else if n > 0 {
		slog.Info("removed submission directories without a row", "count", n)
	}
	if n, err := p.DB.RequeueInterrupted(ctx); err != nil {
		return fmt.Errorf("requeue interrupted submissions: %w", err)
	} else if n > 0 {
		slog.Info("requeued interrupted submissions", "count", n)
	}
	for i := 0; i < p.Workers; i++ {
		p.wg.Add(1)
		go p.worker(ctx, i)
	}

	// A process killed mid-write can leave a ready submission with a
	// truncated or missing sidecar (§17, task 7.2). The sweep costs one
	// 32-byte header read per ready submission, so it runs in the
	// background rather than delaying the listener, and only a genuinely
	// broken index costs a reparse.
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		checked, rebuilt, err := p.VerifyIndexes(ctx)
		if err != nil {
			slog.Warn("checking sidecar indexes at startup", "err", err)
		}
		if rebuilt > 0 {
			slog.Info("rebuilt sidecar indexes at startup", "checked", checked, "rebuilt", rebuilt)
		} else {
			slog.Debug("sidecar indexes checked at startup", "checked", checked)
		}
	}()

	p.Wake()
	// a report parsed, or a mapping changed, while the process was down
	// or before a retrace finished: the reconcile finds and queues it
	if n := p.ReconcileRetraces(ctx); n > 0 {
		slog.Info("queued reports to retrace with their mappings", "count", n)
	}
	return nil
}

// SweepOrphans removes every files/<id>/ directory the database has no
// row for (task 8.12, n37): Receive files the log before it inserts the
// row, and deletion removes the row before the files, so a process killed
// between the two leaves a directory nothing will ever show or delete. It
// runs from Start, before the listener takes uploads, and logs each one.
func (p *Pipeline) SweepOrphans(ctx context.Context) (int, error) {
	entries, err := os.ReadDir(p.Files.FilesDir())
	if err != nil {
		return 0, err
	}
	removed := 0
	var errs []error
	for _, e := range entries {
		id := e.Name()
		if !e.IsDir() || !files.ValidULID(id) {
			continue // not ours to judge
		}
		_, _, serr := p.DB.SubmissionStatus(ctx, id)
		if !errors.Is(serr, store.ErrNotFound) {
			if serr != nil {
				errs = append(errs, serr)
			}
			continue
		}
		if rerr := p.Files.Remove(id); rerr != nil {
			errs = append(errs, rerr)
			continue
		}
		slog.Warn("removed a submission directory with no database row", "id", id)
		removed++
	}
	return removed, errors.Join(errs...)
}

// VerifyIndexes checks every ready submission's sidecar and rebuilds the
// ones that are missing or corrupt (§17). It returns how many it looked at
// and how many it rebuilt. A submission whose rebuild fails is logged and
// the sweep carries on, so one unreadable log never hides the rest; the
// first such failure comes back as err.
func (p *Pipeline) VerifyIndexes(ctx context.Context) (checked, rebuilt int, err error) {
	ids, err := p.DB.ReadyIDs(ctx)
	if err != nil {
		return 0, 0, err
	}
	for _, id := range ids {
		if ctx.Err() != nil {
			return checked, rebuilt, err
		}
		dir, derr := p.Files.SubmissionDir(id)
		if derr != nil {
			if err == nil {
				err = derr
			}
			continue
		}
		checked++
		cerr := files.CheckIndex(filepath.Join(dir, "log.idx"))
		if cerr == nil {
			continue
		}
		if !errors.Is(cerr, files.ErrBadIndex) {
			slog.Warn("could not read a sidecar index", "id", id, "err", cerr)
			if err == nil {
				err = cerr
			}
			continue
		}
		if rerr := p.RebuildIndex(ctx, id); rerr != nil {
			slog.Warn("could not rebuild a sidecar index", "id", id, "err", rerr)
			if err == nil {
				err = rerr
			}
			continue
		}
		rebuilt++
	}
	return checked, rebuilt, err
}

// MaxParseAttempts is how many times a submission may be found mid-parse
// at startup before it is marked failed instead of requeued (task 8.11).
const MaxParseAttempts = 2

// msgCrashLoop is the sentence a submission gets when it was being parsed
// every time the service stopped. It does not blame the log: an operator
// stopping the service twice mid-parse reads the same (task 9.10, N23).
const msgCrashLoop = "Parsing this log was interrupted twice by the service stopping, so Sift set it aside. Retry to parse it once more; if the service stops during the parse again, the server log says why."

// Stop lets running jobs finish (bounded by ctx) and returns.
func (p *Pipeline) Stop(ctx context.Context) {
	if p.stop != nil {
		p.stop()
	}
	done := make(chan struct{})
	go func() { p.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-ctx.Done():
		slog.Warn("pipeline stop timed out; a parse may be left as parsing and will be requeued at next start")
	}
}

// Wake nudges the workers to look for queued work.
func (p *Pipeline) Wake() {
	select {
	case p.wake <- "":
	default:
	}
}

// Receipt is the outcome of one received file.
type Receipt struct {
	Name        string
	ID          string
	Duplicate   bool
	DuplicateOf string // existing id
	DuplicateAt int64  // its uploaded_at
	Logs        int    // how many logs the upload held
	Skipped     []SkippedLog
	// MessageOnly: the report held the tester's message and no log, and
	// was kept as a message-only report (task 13.4).
	MessageOnly bool
	Err         error // a sentence for the admin
}

// SkippedLog is a member of the upload that was already stored (§5.3,
// task 2.10) and so was left out of the submission.
type SkippedLog struct {
	Name string
	Of   string // the submission that holds it; the new submission's own id for a copy inside the same upload
	At   int64  // its uploaded_at
}

// Receive stores one uploaded file. It never returns a partial submission:
// on any failure the staging files are removed and Err says why.
func (p *Pipeline) Receive(ctx context.Context, name string, r io.Reader) Receipt {
	rc := Receipt{Name: name}
	defer logReceipt(&rc)
	tmpUpload := filepath.Join(p.Files.TmpDir(), files.NewULID()+"-upload")
	defer os.Remove(tmpUpload)

	limit := p.MaxUpload
	if limit <= 0 {
		limit = 64 << 20
	}
	n, err := files.WriteAtomic(tmpUpload, tagReads{io.LimitReader(r, limit+1)})
	if err != nil {
		rc.Err = copyError(err, msgUploadCut, msgUploadDisk)
		return rc
	}
	if n > limit {
		rc.Err = fmt.Errorf("The file is larger than the %d MB upload limit.", limit>>20)
		return rc
	}

	res, err := Extract(tmpUpload, p.Registry, p.Limits)
	if err != nil {
		rc.Err = explain(err, msgUnreadable)
		return rc
	}
	defer res.Close()
	rc.Logs = len(res.Members)
	id := files.NewULID()
	if len(res.Members) == 0 {
		p.receiveMessage(ctx, &rc, res, id, name, tmpUpload)
		return rc
	}

	// §5.3, task 2.10: a log seen before — on its own or inside an earlier
	// report — is not stored twice. A report of several logs is hashed
	// member by member first, so the file holds only the new ones; a lone
	// log is hashed while it is written, as before, and checked after.
	kept := res.Members
	skipped := map[string]store.NewLog{} // by member path: two folders may hold the same name (n2)
	if len(res.Members) > 1 {
		kept = kept[:0:0]
		seen := map[string]bool{}
		for _, m := range res.Members {
			sha, size, err := hashMember(m)
			if err != nil {
				rc.Err = explain(err, fmt.Sprintf("Could not read %s inside the zip; it is damaged or incomplete. Export the report again and upload it.", m.Name))
				return rc
			}
			var holder store.LogHolder
			if seen[sha] {
				holder = store.LogHolder{SubmissionID: id, UploadedAt: time.Now().UnixMilli()}
			} else if h, err := p.DB.FindLogBySHA256(ctx, sha); err == nil {
				holder = h
			} else if !errors.Is(err, store.ErrNotFound) {
				rc.Err = sentence(msgDupCheck, err)
				return rc
			}
			seen[sha] = true
			if holder.SubmissionID != "" {
				skipped[m.Path] = store.NewLog{Name: m.Name, SHA256: sha, SizeBytes: size, DuplicateOf: holder.SubmissionID}
				rc.Skipped = append(rc.Skipped, SkippedLog{Name: m.Name, Of: holder.SubmissionID, At: holder.UploadedAt})
				continue
			}
			kept = append(kept, m)
		}
		if len(kept) == 0 {
			rc.Duplicate, rc.DuplicateOf, rc.DuplicateAt = true, rc.Skipped[0].Of, rc.Skipped[0].At
			return rc
		}
	}

	// stream the log to staging while hashing it (§5.3: hash of the
	// decompressed text); the members of a report become one file, each
	// behind a banner, and every member's own hash and line range are kept
	tmpLog := filepath.Join(p.Files.TmpDir(), files.NewULID()+"-log.txt")
	defer os.Remove(tmpLog)
	h := sha256.New()
	cat := newConcat(kept, filepath.Base(name), len(res.Members) > 1)
	logSize, err := files.WriteAtomic(tmpLog, io.TeeReader(tagReads{cat}, h))
	_ = cat.Close()
	if err != nil {
		rc.Err = copyError(err, msgDamaged, msgLogDisk)
		return rc
	}
	sha := hex.EncodeToString(h.Sum(nil))

	if len(res.Members) == 1 {
		if holder, err := p.DB.FindLogBySHA256(ctx, cat.Logs()[0].SHA256); err == nil {
			rc.Duplicate, rc.DuplicateOf, rc.DuplicateAt = true, holder.SubmissionID, holder.UploadedAt
			return rc
		} else if !errors.Is(err, store.ErrNotFound) {
			rc.Err = sentence(msgDupCheck, err)
			return rc
		}
	}
	if dupID, at, err := p.DB.FindBySHA256(ctx, sha); err == nil {
		rc.Duplicate, rc.DuplicateOf, rc.DuplicateAt = true, dupID, at
		return rc
	} else if !errors.Is(err, store.ErrNotFound) {
		rc.Err = sentence(msgDupCheck, err)
		return rc
	}

	// the members in upload order: the written ones with their ranges, the
	// skipped ones with the submission that holds them
	var logs []store.NewLog
	written := cat.Logs()
	for _, m := range res.Members {
		if l, ok := skipped[m.Path]; ok {
			logs = append(logs, l)
			continue
		}
		logs, written = append(logs, written[0]), written[1:]
	}
	dir, err := p.Files.SubmissionDir(id)
	if err != nil {
		rc.Err = sentence(msgFileDisk, err)
		return rc
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		rc.Err = sentence(msgFileDisk, err)
		return rc
	}
	cleanup := func() { _ = p.Files.Remove(id) }

	if err := files.Rename(tmpLog, filepath.Join(dir, "log.txt")); err != nil {
		cleanup()
		rc.Err = sentence(msgFileDisk, err)
		return rc
	}
	if err := fileUpload(res, tmpUpload, filepath.Join(dir, "original."+originalExt(res.Container))); err != nil {
		cleanup()
		rc.Err = sentence(msgFileDisk, err)
		return rc
	}
	if res.Message != "" {
		if _, err := files.WriteAtomic(filepath.Join(dir, "message.txt"), strings.NewReader(res.Message)); err != nil {
			cleanup()
			rc.Err = sentence(msgFileDisk, err)
			return rc
		}
	}

	err = p.DB.InsertSubmission(ctx, store.NewSubmission{
		ID:             id,
		UploadedAt:     time.Now().UnixMilli(),
		OriginalName:   filepath.Base(name),
		ContainerType:  string(res.Container),
		SHA256:         sha,
		SizeBytes:      logSize,
		UserMessage:    res.Message,
		FeedbackReason: res.Reason,
		Platform:       string(res.Platform),
		Logs:           logs,
	})
	if err != nil {
		cleanup()
		// two uploads of one log can both pass the duplicate check before
		// either row exists; the unique index then decides, and the loser
		// is the duplicate it would have been a moment later
		if store.IsDuplicateSHA256(err) {
			if dupID, at, ferr := p.DB.FindBySHA256(ctx, sha); ferr == nil {
				rc.Duplicate, rc.DuplicateOf, rc.DuplicateAt = true, dupID, at
				return rc
			}
		}
		rc.Err = sentence("Could not record the submission in the database. Try the upload again; the server log has the details.", err)
		return rc
	}
	rc.ID = id
	slog.Info("submission received", "id", id, "name", rc.Name, "container", res.Container, "platform", res.Platform, "logs", len(res.Members), "skipped", len(rc.Skipped), "bytes", logSize)
	p.enqueue(id)
	return rc
}

// fileUpload moves the staged upload into its submission's directory. A zip
// is read through an open file, and Windows refuses to rename a file that is
// still open, so the extractor's hold is released first (task 8.1).
// receiveMessage files a report that holds the tester's message and no
// log (task 13.4): the upload and its message, under status "message",
// never queued. Its hash is the message member's path and text, not a
// log's: the path carries the report's UUID and stamp on both platforms,
// so the same report fetched again is a duplicate, and two testers who
// sent the same words are two reports (docs/DECISIONS.md).
func (p *Pipeline) receiveMessage(ctx context.Context, rc *Receipt, res *Result, id, name, staged string) {
	sum := sha256.Sum256([]byte(messageKey(res.MessagePath, res.Message)))
	sha := hex.EncodeToString(sum[:])
	if dupID, at, err := p.DB.FindBySHA256(ctx, sha); err == nil {
		rc.Duplicate, rc.DuplicateOf, rc.DuplicateAt = true, dupID, at
		return
	} else if !errors.Is(err, store.ErrNotFound) {
		rc.Err = sentence(msgDupCheck, err)
		return
	}
	dir, err := p.Files.SubmissionDir(id)
	if err != nil {
		rc.Err = sentence(msgFileDisk, err)
		return
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		rc.Err = sentence(msgFileDisk, err)
		return
	}
	cleanup := func() { _ = p.Files.Remove(id) }
	if err := fileUpload(res, staged, filepath.Join(dir, "original."+originalExt(res.Container))); err != nil {
		cleanup()
		rc.Err = sentence(msgFileDisk, err)
		return
	}
	if _, err := files.WriteAtomic(filepath.Join(dir, "message.txt"), strings.NewReader(res.Message)); err != nil {
		cleanup()
		rc.Err = sentence(msgFileDisk, err)
		return
	}
	err = p.DB.InsertSubmission(ctx, store.NewSubmission{
		ID:             id,
		UploadedAt:     time.Now().UnixMilli(),
		OriginalName:   filepath.Base(name),
		ContainerType:  string(res.Container),
		SHA256:         sha,
		UserMessage:    res.Message,
		FeedbackReason: res.Reason,
		Platform:       string(res.Platform),
		Status:         store.StatusMessage,
	})
	if err != nil {
		cleanup()
		if store.IsDuplicateSHA256(err) {
			if dupID, at, ferr := p.DB.FindBySHA256(ctx, sha); ferr == nil {
				rc.Duplicate, rc.DuplicateOf, rc.DuplicateAt = true, dupID, at
				return
			}
		}
		rc.Err = sentence("Could not record the submission in the database. Try the upload again; the server log has the details.", err)
		return
	}
	rc.ID, rc.MessageOnly = id, true
	slog.Info("submission received", "id", id, "name", rc.Name, "container", res.Container, "platform", res.Platform, "logs", 0, "message_only", true)
}

// messageKey is what a message-only report is hashed by: its message
// member's path and its text, apart from any log's text.
func messageKey(path, message string) string {
	return "message-only\x00" + path + "\x00" + message
}

func fileUpload(res *Result, staged, dest string) error {
	_ = res.Close()
	return files.Rename(staged, dest)
}

func originalExt(c Container) string {
	switch c {
	case Zip:
		return "zip"
	case Gzip:
		return "gz"
	default:
		return "txt"
	}
}

// Retry requeues a failed submission; any other status is
// store.ErrNotFailed (task 8.12, n4).
func (p *Pipeline) Retry(ctx context.Context, id string) error {
	if err := p.DB.RequeueFailed(ctx, id); err != nil {
		return err
	}
	p.enqueue(id)
	return nil
}

func (p *Pipeline) enqueue(id string) {
	select {
	case p.wake <- id:
	default:
		// the durable queue has it; a worker picks it up when it drains
	}
}

func (p *Pipeline) worker(ctx context.Context, n int) {
	defer p.wg.Done()
	for {
		select {
		case <-ctx.Done():
			return
		case id := <-p.rescanQ:
			p.doRescan(ctx, id)
		case id := <-p.retraceQ:
			p.doRetrace(ctx, id)
		case id := <-p.wake:
			if id != "" {
				p.tryProcess(ctx, id)
			}
			// drain the durable queue
			for {
				ids, err := p.DB.QueuedIDs(ctx)
				if err != nil || len(ids) == 0 {
					break
				}
				worked := false
				for _, qid := range ids {
					if ctx.Err() != nil {
						return
					}
					if p.tryProcess(ctx, qid) {
						worked = true
					}
				}
				if !worked {
					break
				}
			}
		}
	}
}

// tryProcess claims and parses one submission; false if it was not queued.
func (p *Pipeline) tryProcess(ctx context.Context, id string) bool {
	ok, err := p.DB.Claim(ctx, id)
	if err != nil {
		slog.Error("claim submission", "id", id, "err", err)
		return false
	}
	if !ok {
		return false
	}
	status := "ready"
	if err := p.process(ctx, id); err != nil {
		if ctx.Err() != nil {
			// shutdown cancelled the worker under this parse: the row stays
			// 'parsing' for RequeueInterrupted at the next start, with its
			// attempt counted, so a file that stops the process every time
			// still ends failed after MaxParseAttempts (task 9.1)
			slog.Info("parse interrupted by shutdown; it resumes at the next start", "id", id)
			if p.onDone != nil {
				p.onDone(id, "interrupted")
			}
			return true
		}
		status = "failed"
		if serr := p.DB.SetParseStatus(context.WithoutCancel(ctx), id, "failed", err.Error()); serr != nil {
			slog.Error("record failure", "id", id, "err", serr)
		}
	}
	if status == "ready" {
		// a version of its lines may have a mapping (task 13.1)
		p.reconcileOne(ctx, id)
	}
	if p.onDone != nil {
		p.onDone(id, status)
	}
	return true
}

// process parses files/<id>/log.txt into log.idx and the database. Any
// error is a sentence for the admin; the raw files stay where they are.
func (p *Pipeline) process(ctx context.Context, id string) (err error) {
	var name string
	defer func() {
		if r := recover(); r != nil {
			slog.Error("parser panic", "id", id, "panic", r, "stack", string(debug.Stack()))
			err = sentence("The parser crashed on this file. The server log has the details; please report it.", fmt.Errorf("panic: %v", r))
		}
		if err != nil && ctx.Err() == nil {
			// one line per failed parse: the sentence the admin reads and
			// the raw error behind it (task 8.10); a parse the shutdown
			// interrupted is not a failure and tryProcess says so
			slog.Warn("parse failed", "id", id, "name", name, "reason", err.Error(), "err", Cause(err))
		}
	}()
	sub, err := p.DB.GetSubmission(ctx, id)
	if err != nil {
		return sentence("Could not load the submission from the database. Retry it; the server log has the details.", err)
	}
	name = sub.OriginalName
	parser, ok := p.Registry.Parser(parse.Platform(sub.Platform))
	if !ok {
		return fmt.Errorf("No parser is registered for platform %q.", sub.Platform)
	}
	dir, err := p.Files.SubmissionDir(id)
	if err != nil {
		return sentence("The submission id is not valid, so its files cannot be found.", err)
	}
	f, err := os.Open(filepath.Join(dir, "log.txt"))
	if err != nil {
		return sentence("The log file is missing from the data directory. Delete this submission and upload the report again.", err)
	}
	defer f.Close()

	start := time.Now()
	w, err := files.NewIndexWriter(filepath.Join(dir, "log.idx"))
	if err != nil {
		return sentence(msgIndexDisk, err)
	}
	rep, err := parser.Parse(f, w)
	if err != nil {
		w.Abort()
		return parseError(err)
	}
	if err := p.inheritHeader(ctx, id, rep); err != nil {
		w.Abort()
		return sentence("Could not read the earlier submission this report shares a log with. Retry it; the server log has the details.", err)
	}
	if err := w.Finish(rep.UTCOffsetMin); err != nil {
		return sentence(msgIndexDisk, err)
	}
	if err := p.DB.StoreReport(ctx, id, rep); err != nil {
		return sentence("Could not store the parsed report in the database. Retry it; the server log has the details.", err)
	}
	if p.Analyzer != nil {
		if err := p.Analyzer.Analyze(ctx, id); err != nil {
			return sentence("The log parsed, but analysis failed. Retry it; the server log has the details.", err)
		}
	}
	// ready only now: a reader that sees ready must also see the events
	if err := p.DB.SetParseStatus(ctx, id, "ready", ""); err != nil {
		return sentence("Could not mark the submission ready in the database. Retry it; the server log has the details.", err)
	}
	slog.Info("parsed", "id", id, "lines", rep.LineCount, "entries", rep.EntryCount, "warnings", len(rep.Warnings), "offset_min", rep.UTCOffsetMin, "took", time.Since(start).Round(time.Millisecond))
	return nil
}

// inheritHeader fills the device and app fields a parse found nothing for
// from the submission that holds one of this report's skipped logs (task
// 8.12, n20). A report whose already-stored member carried the launch
// block — the only header an iOS log has — would otherwise list as
// "Unknown device": its header is in the log that was left out. Members
// are tried in upload order and only empty fields are filled.
func (p *Pipeline) inheritHeader(ctx context.Context, id string, rep *parse.Report) error {
	f := &rep.Fields
	if f.Model != "" || f.OSVersion != "" {
		return nil
	}
	logs, err := p.DB.LogsFor(ctx, id)
	if err != nil {
		return err
	}
	for _, l := range logs {
		if l.DuplicateOf == "" || l.DuplicateOf == id {
			continue
		}
		h, err := p.DB.GetSubmission(ctx, l.DuplicateOf)
		if errors.Is(err, store.ErrNotFound) {
			continue // deleted since
		}
		if err != nil {
			return err
		}
		if h.Model == "" && h.OSVersion == "" {
			continue
		}
		fill := func(dst *string, src string) {
			if *dst == "" {
				*dst = src
			}
		}
		fill(&f.Manufacturer, h.Manufacturer)
		fill(&f.Model, h.Model)
		fill(&f.Product, h.Product)
		fill(&f.OSVersion, h.OSVersion)
		fill(&f.OSBuild, h.OSBuild)
		fill(&f.AppVersion, h.AppVersion)
		fill(&f.Locale, h.Locale)
		return nil
	}
	return nil
}

// RebuildIndex regenerates log.idx from log.txt for a ready submission
// whose index is missing or corrupt (§17), without touching the database.
func (p *Pipeline) RebuildIndex(ctx context.Context, id string) error {
	sub, err := p.DB.GetSubmission(ctx, id)
	if err != nil {
		return err
	}
	parser, ok := p.Registry.Parser(parse.Platform(sub.Platform))
	if !ok {
		return fmt.Errorf("no parser for platform %q", sub.Platform)
	}
	dir, err := p.Files.SubmissionDir(id)
	if err != nil {
		return err
	}
	f, err := os.Open(filepath.Join(dir, "log.txt"))
	if err != nil {
		return err
	}
	defer f.Close()
	w, err := files.NewIndexWriter(filepath.Join(dir, "log.idx"))
	if err != nil {
		return err
	}
	rep, err := parser.Parse(f, w)
	if err != nil {
		w.Abort()
		return err
	}
	slog.Warn("rebuilt sidecar index", "id", id)
	return w.Finish(rep.UTCOffsetMin)
}

// Analyzer is the analysis pass run after a parse and on rescan.
// internal/analyze implements it; ingest does not import that package.
type Analyzer interface {
	Analyze(ctx context.Context, id string) error
}

// Rescan queues an analysis-only pass for submissions (§8.4) and returns
// how many were newly queued; ids already waiting are skipped. The rescan
// queue is in memory: a rescan is a manual action the admin repeats if
// the process restarts mid-way, unlike parsing, which is durable.
func (p *Pipeline) Rescan(ids ...string) int {
	n := 0
	p.rescanMu.Lock()
	defer p.rescanMu.Unlock()
	for _, id := range ids {
		if p.rescanning[id] {
			continue
		}
		select {
		case p.rescanQ <- id:
			p.rescanning[id] = true
			n++
		default:
			slog.Warn("rescan queue full; not queued", "id", id)
		}
	}
	return n
}

// RescanAll queues every parsed submission.
func (p *Pipeline) RescanAll(ctx context.Context) (int, error) {
	ids, err := p.DB.ReadyIDs(ctx)
	if err != nil {
		return 0, err
	}
	return p.Rescan(ids...), nil
}

// Rescanning reports whether a submission has a rescan queued or running.
func (p *Pipeline) Rescanning(id string) bool {
	p.rescanMu.Lock()
	defer p.rescanMu.Unlock()
	return p.rescanning[id]
}

func (p *Pipeline) doRescan(ctx context.Context, id string) {
	defer func() {
		p.rescanMu.Lock()
		delete(p.rescanning, id)
		p.rescanMu.Unlock()
		if p.onDone != nil {
			p.onDone(id, "rescanned")
		}
	}()
	if p.Analyzer == nil {
		return
	}
	start := time.Now()
	if err := p.Analyzer.Analyze(ctx, id); err != nil {
		slog.Warn("rescan failed", "id", id, "err", err)
		return
	}
	slog.Info("rescanned", "id", id, "took", time.Since(start).Round(time.Millisecond))
}

// Status is the queue snapshot behind the /jobs fragment.
type Status struct {
	Queued, Parsing, Rescanning, Retracing int
}

// Busy is whether anything is still waiting or running.
func (s Status) Busy() bool { return s.Queued+s.Parsing+s.Rescanning+s.Retracing > 0 }

// Status counts queued and parsing submissions from the database and
// rescans from memory.
func (p *Pipeline) Status(ctx context.Context) (Status, error) {
	q, parsing, err := p.DB.QueueCounts(ctx)
	if err != nil {
		return Status{}, err
	}
	p.rescanMu.Lock()
	n := len(p.rescanning)
	p.rescanMu.Unlock()
	p.retraceMu.Lock()
	rt := len(p.retracing)
	p.retraceMu.Unlock()
	return Status{Queued: q, Parsing: parsing, Rescanning: n, Retracing: rt}, nil
}

// hashMember reads one member to the end for its content hash and size.
func hashMember(m Member) (sha string, size int64, err error) {
	rc, err := m.Open()
	if err != nil {
		return "", 0, err
	}
	defer rc.Close()
	h := sha256.New()
	n, err := io.Copy(h, rc)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}
