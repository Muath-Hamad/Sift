package ingest

import (
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/Muath-Hamad/sift/internal/files"
	"github.com/Muath-Hamad/sift/internal/retrace"
	"github.com/Muath-Hamad/sift/internal/store"
)

// Mapping files (task 13.1): the admin uploads the mapping.txt an Android
// release build wrote, for the app version its logs carry, and every
// report with lines of that version is retraced in the background.

// MaxMappingBytes caps a mapping, uploaded or unpacked. A large app's
// mapping runs to tens of megabytes; SIFT_MAX_UPLOAD_MB, sized for logs,
// would refuse one, so a mapping has its own bound.
const MaxMappingBytes = 1 << 30

// versionRe is what an app version may look like: the LOGGER lines write
// "5.24.7.40", and some builds add a suffix ("5.24.7.40-beta").
var versionRe = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z._+-]{0,63}$`)

// ValidVersion reports whether s can name an app version.
func ValidVersion(s string) bool { return versionRe.MatchString(s) }

// ReceiveMapping stores an uploaded mapping for version, replacing the
// one the version had, and sends the reports it touches through the
// retrace. A mapping may arrive as mapping.txt, gzipped, or zipped with
// mapping.txt inside. Any error is a sentence for the admin.
func (p *Pipeline) ReceiveMapping(ctx context.Context, version, name string, r io.Reader, by string) (*store.Mapping, error) {
	version = strings.TrimSpace(version)
	if !ValidVersion(version) {
		return nil, errors.New("Pick the app version this mapping is for: the version its logs' lines start with, such as 5.24.7.40.")
	}
	staged, err := os.CreateTemp(p.Files.MappingsDir(), ".upload-*")
	if err != nil {
		return nil, sentence("Could not write to the data directory. The server log has the details.", err)
	}
	stagedName := staged.Name()
	defer func() {
		staged.Close()
		_ = os.Remove(stagedName)
	}()
	n, err := io.Copy(staged, io.LimitReader(r, MaxMappingBytes+1))
	if err != nil {
		return nil, sentence("The upload was cut off before the end. Try again.", err)
	}
	if n > MaxMappingBytes {
		return nil, fmt.Errorf("The mapping is larger than %d MB. Zip or gzip it and upload it again.", MaxMappingBytes>>20)
	}
	if n == 0 {
		return nil, errors.New("The file is empty. Upload the mapping.txt the release build wrote (app/build/outputs/mapping/<variant>/mapping.txt).")
	}
	text, closeText, err := mappingText(staged, n)
	if err != nil {
		return nil, err
	}
	defer closeText()

	// unpack into the mappings directory under a temporary name, hashing
	// as it goes; the file takes its hash as its name only once checked
	out, err := os.CreateTemp(p.Files.MappingsDir(), ".mapping-*")
	if err != nil {
		return nil, sentence("Could not write to the data directory. The server log has the details.", err)
	}
	outName := out.Name()
	keep := false
	defer func() {
		if !keep {
			out.Close()
			_ = os.Remove(outName)
		}
	}()
	h := sha256.New()
	size, err := io.Copy(io.MultiWriter(out, h), io.LimitReader(text, MaxMappingBytes+1))
	if err != nil {
		return nil, sentence("The mapping could not be unpacked: the archive is damaged.", err)
	}
	if size > MaxMappingBytes {
		return nil, fmt.Errorf("The unpacked mapping is larger than %d MB, more than any app's mapping should be.", MaxMappingBytes>>20)
	}
	if err := out.Sync(); err != nil {
		return nil, sentence("Could not write to the data directory. The server log has the details.", err)
	}
	if _, err := out.Seek(0, io.SeekStart); err != nil {
		return nil, sentence("Could not read the mapping back. The server log has the details.", err)
	}
	_, info, err := retrace.Read(bufio.NewReader(out), nil)
	if err != nil {
		if errors.Is(err, retrace.ErrNotMapping) {
			return nil, errors.New(err.Error() + " Upload the mapping.txt the release build wrote, not a log or a usage/seeds file.")
		}
		return nil, fmt.Errorf("This file is not an R8 or ProGuard mapping: %s.", err)
	}
	if err := out.Close(); err != nil {
		return nil, sentence("Could not write to the data directory. The server log has the details.", err)
	}
	sha := hex.EncodeToString(h.Sum(nil))
	dest, err := p.Files.MappingPath(sha)
	if err != nil {
		return nil, err
	}
	if err := files.Rename(outName, dest); err != nil {
		return nil, sentence("Could not write to the data directory. The server log has the details.", err)
	}
	keep = true

	m := store.Mapping{Version: version, SHA256: sha, Size: size, Classes: int64(info.Classes), Compiler: info.Compiler,
		FileName: path.Base(strings.ReplaceAll(name, `\`, "/")), UploadedAt: time.Now().UnixMilli(), UploadedBy: by}
	replaced, err := p.DB.PutMapping(ctx, m)
	if err != nil {
		return nil, sentence("Could not record the mapping in the database. The server log has the details.", err)
	}
	if replaced != "" && replaced != sha {
		p.dropMappingFile(ctx, replaced)
	}
	slog.Info("mapping received", "version", version, "classes", info.Classes, "bytes", size, "sha256", sha, "replaced", replaced != "")
	p.ReconcileRetraces(ctx)
	return &m, nil
}

// DeleteMapping removes a version's mapping; its reports go back to the
// names the log wrote.
func (p *Pipeline) DeleteMapping(ctx context.Context, version string) error {
	sha, err := p.DB.DeleteMapping(ctx, version)
	if err != nil {
		return err
	}
	p.dropMappingFile(ctx, sha)
	slog.Info("mapping deleted", "version", version)
	p.ReconcileRetraces(ctx)
	return nil
}

// dropMappingFile removes a mapping file no version names any more.
func (p *Pipeline) dropMappingFile(ctx context.Context, sha string) {
	inUse, err := p.DB.MappingFileInUse(ctx, sha)
	if err != nil || inUse {
		return
	}
	if fp, err := p.Files.MappingPath(sha); err == nil {
		if err := os.Remove(fp); err != nil && !errors.Is(err, os.ErrNotExist) {
			slog.Warn("could not remove a mapping file no version uses", "sha256", sha, "err", err)
		}
	}
}

// mappingText opens the mapping inside an upload: the file itself, its
// gunzipped text, or the mapping.txt in a zip — the one member named so,
// or the zip's only file.
func mappingText(f *os.File, size int64) (io.Reader, func(), error) {
	head := make([]byte, 4)
	if _, err := f.ReadAt(head, 0); err != nil && !errors.Is(err, io.EOF) {
		return nil, nil, sentence("Could not read the upload back. The server log has the details.", err)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, nil, sentence("Could not read the upload back. The server log has the details.", err)
	}
	nothing := func() {}
	switch {
	case bytes.HasPrefix(head, []byte{0x1F, 0x8B}):
		gz, err := gzip.NewReader(f)
		if err != nil {
			return nil, nil, errors.New("The .gz file is damaged and cannot be unpacked.")
		}
		return gz, func() { gz.Close() }, nil
	case bytes.HasPrefix(head, []byte("PK\x03\x04")):
		zr, err := zip.NewReader(f, size)
		if err != nil {
			return nil, nil, errors.New("The zip is damaged and cannot be opened.")
		}
		var pick *zip.File
		var only []*zip.File
		for _, zf := range zr.File {
			if zf.FileInfo().IsDir() || strings.HasPrefix(zf.Name, "__MACOSX/") {
				continue
			}
			only = append(only, zf)
			if path.Base(zf.Name) == "mapping.txt" {
				if pick != nil {
					return nil, nil, errors.New("The zip holds more than one mapping.txt. Upload each version's mapping on its own.")
				}
				pick = zf
			}
		}
		if pick == nil && len(only) == 1 {
			pick = only[0]
		}
		if pick == nil {
			return nil, nil, errors.New("The zip has no mapping.txt in it. Zip the mapping.txt the release build wrote, or upload it as it is.")
		}
		rc, err := pick.Open()
		if err != nil {
			return nil, nil, errors.New("The mapping inside the zip cannot be opened: it is encrypted or damaged.")
		}
		return rc, func() { rc.Close() }, nil
	}
	return f, nothing, nil
}
