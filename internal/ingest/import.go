package ingest

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// The admin's import from MinIO (task 11.14), the one exception to Sift's
// no-outbound-calls rule, accepted by the owner and the repository's owner.
// Sift's own code still dials nothing. It runs the command the deployment
// put in SIFT_MINIO_COMMAND, which copies the debug logs uploaded in a
// date range into an empty folder, and then reads every file the command
// left there through Receive, exactly as it reads an upload.
//
// The command is a line of words, not a shell script: Sift splits it and
// expands $NAME itself (Words), so it runs in the distroless image, which
// has no shell. The range and the folder reach it as variables:
//
//	SIFT_IMPORT_DIR                  the empty folder to fill
//	SIFT_FROM, SIFT_TO               the range, RFC 3339 in UTC; TO is exclusive
//	SIFT_FROM_DATE, SIFT_TO_DATE     its first and last day, 2006-01-02
//	SIFT_NEWER_THAN, SIFT_OLDER_THAN the range as mc durations from now: 7d, 0s
//
// The command gets Sift's environment too, less its passwords, so the
// credentials a deployment sets for it in .env (MC_HOST_<alias> for mc)
// reach it.

// ErrImportRunning is a second import while one runs.
var ErrImportRunning = errors.New("an import is already running")

// importMaxFiles caps one run by default: a range that brings more is
// read up to the cap, and the rest is refused with a sentence.
const importMaxFiles = 500

// The states of an import, in order.
const (
	ImportFetching = "fetching" // the command runs
	ImportReading  = "reading"  // Sift reads the files it left
	ImportDone     = "done"
	ImportFailed   = "failed"
)

// ImportRun is one import: who started it, the range, how far it got, and
// a receipt per file, as an upload has.
type ImportRun struct {
	By       string
	From, To time.Time // To is exclusive
	Started  time.Time
	Finished time.Time // zero while it runs
	State    string
	Sentence string // why it failed, or that it found nothing
	Output   string // the command's last lines
	Files    int    // the files the command left
	Receipts []Receipt
}

// Running is whether the run has not finished.
func (r *ImportRun) Running() bool { return r.State == ImportFetching || r.State == ImportReading }

// Importer runs the import command, one run at a time, and keeps the last.
type Importer struct {
	Command string        // SIFT_MINIO_COMMAND; empty turns the import off
	Timeout time.Duration // SIFT_MINIO_TIMEOUT
	TmpDir  string        // where each run's folder goes: DATA_DIR/tmp, cleared at startup
	// Receive reads one file as an upload: the pipeline's Receive.
	Receive func(ctx context.Context, name string, r io.Reader) Receipt
	// MaxFiles caps one run; 0 is importMaxFiles.
	MaxFiles int
	// Base is the runs' parent context, the server's: a shutdown stops a
	// run. Nil is context.Background.
	Base context.Context

	mu   sync.Mutex
	last *ImportRun
}

// On is whether an import is configured.
func (im *Importer) On() bool { return im != nil && im.Command != "" }

// Last is a copy of the latest run, nil before the first.
func (im *Importer) Last() *ImportRun {
	im.mu.Lock()
	defer im.mu.Unlock()
	if im.last == nil {
		return nil
	}
	c := *im.last
	c.Receipts = append([]Receipt(nil), im.last.Receipts...)
	return &c
}

// Start begins an import of the logs uploaded from from until to, in the
// background under Base, and returns the run as it starts;
// ErrImportRunning while another one runs.
func (im *Importer) Start(by string, from, to time.Time) (*ImportRun, error) {
	im.mu.Lock()
	if im.last != nil && im.last.Running() {
		im.mu.Unlock()
		return nil, ErrImportRunning
	}
	run := &ImportRun{By: by, From: from, To: to, Started: time.Now(), State: ImportFetching}
	im.last = run
	im.mu.Unlock()
	slog.Info("import started", "by", by, "from", from.UTC().Format(time.RFC3339), "to", to.UTC().Format(time.RFC3339))
	ctx := im.Base
	if ctx == nil {
		ctx = context.Background()
	}
	go im.run(ctx, run)
	return im.Last(), nil
}

// update changes the run under the lock.
func (im *Importer) update(run *ImportRun, f func(*ImportRun)) {
	im.mu.Lock()
	defer im.mu.Unlock()
	f(run)
}

// finish ends the run with its state and sentence.
func (im *Importer) finish(run *ImportRun, state, sentence string) {
	im.update(run, func(r *ImportRun) { r.State, r.Sentence, r.Finished = state, sentence, time.Now() })
	added, dup, refused := 0, 0, 0
	for _, rc := range run.Receipts {
		switch {
		case rc.Err != nil:
			refused++
		case rc.Duplicate:
			dup++
		default:
			added++
		}
	}
	slog.Info("import finished", "by", run.By, "state", state, "files", run.Files, "added", added, "duplicates", dup, "refused", refused, "why", sentence)
}

func (im *Importer) run(ctx context.Context, run *ImportRun) {
	dir, err := importDir(im.TmpDir)
	if err != nil {
		slog.Error("import: no folder", "dir", im.TmpDir, "err", err)
		im.finish(run, ImportFailed, "Sift could not make a folder for the import in its data directory's tmp folder. Check that Sift can write there.")
		return
	}
	state, sentence := im.fetchAndRead(ctx, run, dir)
	// the run ends with its folder gone, so whoever sees it finished finds
	// nothing left behind (12.6)
	if err := os.RemoveAll(dir); err != nil {
		slog.Warn("import: could not remove its folder", "dir", dir, "err", err)
	}
	im.finish(run, state, sentence)
}

// fetchAndRead runs the command in dir and reads what it left there as
// uploads. It says how the run ends; run finishes the run once dir is gone.
func (im *Importer) fetchAndRead(ctx context.Context, run *ImportRun, dir string) (state, sentence string) {
	vars := ImportVars(dir, run.From, run.To, time.Now())
	words, err := Words(im.Command, func(name string) string {
		if v, ok := vars[name]; ok {
			return v
		}
		return os.Getenv(name)
	})
	if err != nil {
		return ImportFailed, "SIFT_MINIO_COMMAND does not read as a command: " + err.Error() + "."
	}
	timeout := im.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Minute
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, words[0], words[1:]...)
	cmd.Dir = dir
	cmd.Env = childEnv(os.Environ(), vars)
	var out tailBuffer
	cmd.Stdout, cmd.Stderr = &out, &out
	cmd.WaitDelay = 5 * time.Second
	err = cmd.Run()
	im.update(run, func(r *ImportRun) { r.Output = out.String() })
	var exit *exec.ExitError
	switch {
	case err == nil:
	case ctx.Err() != nil:
		return ImportFailed, "The import stopped because Sift is shutting down."
	case errors.Is(cctx.Err(), context.DeadlineExceeded):
		return ImportFailed, fmt.Sprintf("The import command ran longer than SIFT_MINIO_TIMEOUT (%s) and was stopped. Import fewer days, or raise the timeout.", timeout)
	case errors.As(err, &exit):
		return ImportFailed, fmt.Sprintf("The import command failed (exit status %d)%s", exit.ExitCode(), lastWords(out.String()))
	case errors.Is(err, exec.ErrNotFound), errors.Is(err, fs.ErrNotExist):
		return ImportFailed, fmt.Sprintf("Sift could not find %s, the program SIFT_MINIO_COMMAND runs, where Sift runs. Install it there (README, Import from MinIO) or change the command.", filepath.Base(words[0]))
	default:
		slog.Error("import: the command did not start", "command", words[0], "err", err)
		return ImportFailed, "Sift could not start the import command. Sift's log has the reason."
	}

	paths, err := importFiles(dir)
	if err != nil {
		slog.Error("import: could not list what the command fetched", "dir", dir, "err", err)
		return ImportFailed, "Sift could not read the folder the import command filled. Sift's log has the reason."
	}
	im.update(run, func(r *ImportRun) { r.Files, r.State = len(paths), ImportReading })
	if len(paths) == 0 {
		return ImportDone, fmt.Sprintf("The command left no files: no debug logs were uploaded from %s until %s, or the command puts them somewhere other than $SIFT_IMPORT_DIR.",
			run.From.UTC().Format("Jan 2 15:04"), run.To.UTC().Format("Jan 2 15:04 MST"))
	}
	limit := im.MaxFiles
	if limit <= 0 {
		limit = importMaxFiles
	}
	for i, p := range paths {
		rc := Receipt{Name: filepath.Base(p)}
		switch {
		case ctx.Err() != nil:
			return ImportFailed, "The import stopped because Sift is shutting down."
		case i >= limit:
			rc.Err = fmt.Errorf("Not read: one import reads at most %d files. Import fewer days.", limit)
		default:
			rc = im.receive(ctx, p)
		}
		im.update(run, func(r *ImportRun) { r.Receipts = append(r.Receipts, rc) })
	}
	return ImportDone, ""
}

// receive reads one fetched file as an upload of the same name.
func (im *Importer) receive(ctx context.Context, path string) Receipt {
	f, err := os.Open(path)
	if err != nil {
		slog.Error("import: could not open a fetched file", "path", path, "err", err)
		return Receipt{Name: filepath.Base(path), Err: errors.New("Sift could not open this file after the import command fetched it.")}
	}
	defer f.Close()
	return im.Receive(ctx, filepath.Base(path), f)
}

// importDir makes a run's empty folder under tmp.
func importDir(tmp string) (string, error) {
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		return "", err
	}
	return os.MkdirTemp(tmp, "import-*")
}

// ImportVars are the variables a run gives its command, now being the
// moment it starts. TO is exclusive, so SIFT_TO_DATE is the day before
// it when it falls on midnight.
func ImportVars(dir string, from, to, now time.Time) map[string]string {
	return map[string]string{
		"SIFT_IMPORT_DIR": dir,
		"SIFT_FROM":       from.UTC().Format(time.RFC3339),
		"SIFT_TO":         to.UTC().Format(time.RFC3339),
		"SIFT_FROM_DATE":  from.UTC().Format("2006-01-02"),
		"SIFT_TO_DATE":    to.Add(-time.Nanosecond).UTC().Format("2006-01-02"),
		"SIFT_NEWER_THAN": mcDuration(now.Sub(from)),
		"SIFT_OLDER_THAN": mcDuration(now.Sub(to)),
	}
}

// mcDuration writes d the way mc's --newer-than and --older-than read it:
// days, hours, minutes and seconds, as "7d", "6d23h59m" or "0s".
func mcDuration(d time.Duration) string {
	d = d.Round(time.Second)
	if d <= 0 {
		return "0s"
	}
	var b strings.Builder
	for _, u := range []struct {
		unit time.Duration
		name string
	}{{24 * time.Hour, "d"}, {time.Hour, "h"}, {time.Minute, "m"}, {time.Second, "s"}} {
		if n := d / u.unit; n > 0 {
			fmt.Fprintf(&b, "%d%s", n, u.name)
			d -= n * u.unit
		}
	}
	return b.String()
}

// childEnv is the command's environment: Sift's own, less its passwords,
// with the run's variables in place of any of the same name.
func childEnv(env []string, vars map[string]string) []string {
	out := make([]string, 0, len(env)+len(vars))
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		if _, mine := vars[k]; mine || (strings.HasPrefix(k, "SIFT_") && strings.HasSuffix(k, "_PASSWORD")) {
			continue
		}
		out = append(out, kv)
	}
	names := make([]string, 0, len(vars))
	for k := range vars {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		out = append(out, k+"="+vars[k])
	}
	return out
}

// importFiles lists the regular files under dir, in path order, leaving
// out hidden ones (.DS_Store) and the Finder's __MACOSX copies.
func importFiles(dir string) ([]string, error) {
	var out []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == dir {
			return nil
		}
		if name := d.Name(); strings.HasPrefix(name, ".") || name == "__MACOSX" {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type().IsRegular() {
			out = append(out, p)
		}
		return nil
	})
	sort.Strings(out)
	return out, err
}

// tailBuffer keeps the last few kilobytes a command wrote.
type tailBuffer struct {
	mu sync.Mutex
	b  []byte
}

const tailMax = 8 << 10

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if len(t.b) > tailMax {
		t.b = t.b[len(t.b)-tailMax:]
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.b)
}

// lastWords is ": " and the last line the command wrote, for a sentence,
// or "." when it wrote nothing.
func lastWords(out string) string {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	last := strings.TrimSpace(lines[len(lines)-1])
	if last == "" {
		return "."
	}
	if r := []rune(last); len(r) > 200 {
		last = string(r[:200]) + "…"
	}
	return ": " + last
}

// Words splits a command line into its words as a POSIX shell does for a
// simple command, expanding $NAME and ${NAME} through lookup:
//
//   - words are separated by blanks outside quotes;
//   - '…' keeps everything in it as it is; "…" keeps blanks and expands $;
//   - a backslash outside single quotes keeps the next character as it is
//     (inside double quotes only before $, ", \ and `);
//   - an expanded value is part of one word, never split or globbed.
//
// There are no pipes, redirections, globs or $(…): a command that needs
// them runs sh -c '…' itself, where the system has a shell. An unclosed
// quote or an empty line is an error.
func Words(line string, lookup func(string) string) ([]string, error) {
	var (
		words  []string
		cur    strings.Builder
		inWord bool
		quote  rune
	)
	rs := []rune(line)
	for i := 0; i < len(rs); i++ {
		c := rs[i]
		if quote == '\'' {
			if c == '\'' {
				quote = 0
			} else {
				cur.WriteRune(c)
			}
			continue
		}
		switch c {
		case '\\':
			inWord = true
			if i+1 == len(rs) || (quote == '"' && !strings.ContainsRune("$\"\\`", rs[i+1])) {
				cur.WriteRune(c)
				continue
			}
			i++
			cur.WriteRune(rs[i])
		case '\'':
			inWord = true
			if quote == '"' {
				cur.WriteRune(c)
			} else {
				quote = '\''
			}
		case '"':
			inWord = true
			if quote == '"' {
				quote = 0
			} else {
				quote = '"'
			}
		case '$':
			inWord = true
			name, n := varName(rs[i+1:])
			if name == "" {
				cur.WriteRune(c)
				continue
			}
			cur.WriteString(lookup(name))
			i += n
		case ' ', '\t', '\n':
			if quote == '"' {
				cur.WriteRune(c)
				continue
			}
			if inWord {
				words = append(words, cur.String())
				cur.Reset()
				inWord = false
			}
		default:
			inWord = true
			cur.WriteRune(c)
		}
	}
	if quote != 0 {
		return nil, fmt.Errorf("a %c quote is not closed", quote)
	}
	if inWord {
		words = append(words, cur.String())
	}
	if len(words) == 0 {
		return nil, errors.New("it is empty")
	}
	return words, nil
}

// varName reads the variable name after a $: NAME or {NAME}, and how many
// runes it took; "" when what follows is not one, and the $ is kept.
func varName(rs []rune) (string, int) {
	isName := func(c rune, first bool) bool {
		return c == '_' || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (!first && c >= '0' && c <= '9')
	}
	if len(rs) > 0 && rs[0] == '{' {
		for j := 1; j < len(rs); j++ {
			if rs[j] == '}' {
				if j == 1 {
					return "", 0
				}
				return string(rs[1:j]), j + 1
			}
			if !isName(rs[j], j == 1) {
				return "", 0
			}
		}
		return "", 0
	}
	j := 0
	for j < len(rs) && isName(rs[j], j == 0) {
		j++
	}
	return string(rs[:j]), j
}
