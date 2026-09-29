package ingest

import (
	"errors"
	"io"
	"log/slog"

	"github.com/Muath-Hamad/sift/internal/parse"
)

// UserError is an ingest failure as the admin reads it (design spec §10,
// task 8.10): Sentence says what happened and what to do, in words, with no
// server path and no Go error in it. Err is the raw cause; it reaches the
// server log through Cause and never the page.
type UserError struct {
	Sentence string
	Err      error
}

func (e *UserError) Error() string { return e.Sentence }
func (e *UserError) Unwrap() error { return e.Err }

// sentence wraps a raw error in the sentence the admin sees.
func sentence(s string, err error) error { return &UserError{Sentence: s, Err: err} }

// Cause is the raw detail behind an error for the server log: the first
// wrapped error of a UserError, or the error itself. It is never shown in
// the UI.
func Cause(err error) string {
	if err == nil {
		return ""
	}
	// a sentence wrapped in a sentence (extract's damaged-zip error inside
	// Receive's explain) still names the raw error underneath
	var ue *UserError
	for errors.As(err, &ue) && ue.Err != nil {
		err = ue.Err
	}
	return err.Error()
}

// known reports whether err is already a sentence for the admin: a
// UserError anywhere in its chain, or one of the sentinel sentences.
func known(err error) (string, bool) {
	var ue *UserError
	if errors.As(err, &ue) {
		return ue.Sentence, true
	}
	for _, s := range []error{ErrNotLog, ErrNoLogInZip, ErrMultipleLogs, ErrUnsafePath, ErrTooManyLogs} {
		if errors.Is(err, s) {
			return s.Error(), true
		}
	}
	return "", false
}

// explain turns err into what the admin sees: the sentence it already
// carries, or fallback. The raw error stays wrapped for the log.
func explain(err error, fallback string) error {
	if s, ok := known(err); ok {
		return &UserError{Sentence: s, Err: err}
	}
	return &UserError{Sentence: fallback, Err: err}
}

// readFailure marks an error that came from the reading side of a copy —
// a damaged archive, a truncated gzip, a client that went away — so it
// can be told apart from a disk that would not take the bytes.
type readFailure struct{ err error }

func (r *readFailure) Error() string { return r.err.Error() }
func (r *readFailure) Unwrap() error { return r.err }

// tagReads wraps every error but io.EOF that r returns in a readFailure.
type tagReads struct{ r io.Reader }

func (t tagReads) Read(p []byte) (int, error) {
	n, err := t.r.Read(p)
	if err != nil && err != io.EOF {
		err = &readFailure{err}
	}
	return n, err
}

// copyError chooses the sentence for a failed copy: the one the error
// already carries (a decompression bomb), readSide when the source broke,
// writeSide when the disk did.
func copyError(err error, readSide, writeSide string) error {
	if _, ok := known(err); ok {
		return explain(err, "")
	}
	var rf *readFailure
	if errors.As(err, &rf) {
		return sentence(readSide, err)
	}
	return sentence(writeSide, err)
}

// The sentences ingest shows for failures that are not the upload's own
// fault or that come from below it. None carries a path or a Go error.
const (
	msgUploadCut  = "Could not store the upload: it stopped arriving before the end. Try again."
	msgUploadDisk = "Could not store the upload: the server could not write to its data directory. Check its free space and permissions, then try again."
	msgUnreadable = "Could not open the upload on the server. Try again; the server log has the details."
	msgDamaged    = "Could not extract the log: the file is damaged or incomplete. Export the report again and upload it."
	msgLogDisk    = "Could not extract the log: the server could not write to its data directory. Check its free space and permissions, then try again."
	msgFileDisk   = "Could not file the report in the data directory. Check its free space and permissions, then try again."
	msgDupCheck   = "Could not check the report against earlier uploads because the database did not answer. Try again."
	msgIndexDisk  = "Could not write the log's index to the data directory. Check its free space and permissions, then retry."
	msgParseRead  = "Could not parse the log: reading it or writing its index failed. Retry it; the server log has the details."
)

// parseError words a parser's failure for the admin: a parse.Sentence is
// what is wrong with the file and is shown as it is; anything else is a
// read or write failure and gets msgParseRead, the raw error kept for the
// log.
func parseError(err error) error {
	var s parse.Sentence
	if errors.As(err, &s) {
		return sentence(string(s), err)
	}
	if s, ok := known(err); ok {
		return sentence(s, err)
	}
	return sentence(msgParseRead, err)
}

// logReceipt writes the one server log line a rejected or duplicate upload
// gets (task 8.10); an accepted one is logged where it is filed.
func logReceipt(rc *Receipt) {
	switch {
	case rc.Err != nil:
		slog.Warn("upload rejected", "name", rc.Name, "reason", rc.Err.Error(), "err", Cause(rc.Err))
	case rc.Duplicate:
		slog.Info("duplicate upload", "name", rc.Name, "duplicate_of", rc.DuplicateOf, "logs", rc.Logs, "skipped", len(rc.Skipped))
	}
}
