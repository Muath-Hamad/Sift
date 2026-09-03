package files

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ---- 7.3 / 7.2: the cheap sidecar check and the storage totals ----

// TestCheckIndexAcceptsAGoodIndexAndRejectsDamage covers every way a
// sidecar can be unusable without reading it into memory.
func TestCheckIndexAcceptsAGoodIndexAndRejectsDamage(t *testing.T) {
	idxPath, _, _ := buildMockIndex(t)
	good, err := os.ReadFile(idxPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckIndex(idxPath); err != nil {
		t.Fatalf("a freshly written index failed the check: %v", err)
	}

	dir := t.TempDir()
	damaged := map[string][]byte{
		"empty":            {},
		"header only":      good[:headerSize],
		"truncated body":   good[:headerSize+16],
		"half":             good[:len(good)/2],
		"foreign magic":    append([]byte("NOTSIFT!"), good[8:]...),
		"shorter than one": good[:8],
	}
	for name, body := range damaged {
		p := filepath.Join(dir, "log.idx")
		if err := os.WriteFile(p, body, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := CheckIndex(p); !errors.Is(err, ErrBadIndex) {
			t.Errorf("CheckIndex on a %s index = %v, want ErrBadIndex", name, err)
		}
		// OpenIndex must agree: the cheap check may not pass something the
		// real reader would reject.
		if _, err := OpenIndex(p); !errors.Is(err, ErrBadIndex) {
			t.Errorf("OpenIndex on a %s index = %v, want ErrBadIndex", name, err)
		}
	}

	// a wrong version byte
	wrong := append([]byte(nil), good...)
	wrong[8] = 9
	p := filepath.Join(dir, "version.idx")
	if err := os.WriteFile(p, wrong, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := CheckIndex(p); !errors.Is(err, ErrBadIndex) {
		t.Errorf("CheckIndex on a future index version = %v, want ErrBadIndex", err)
	}

	// missing entirely
	if err := CheckIndex(filepath.Join(dir, "absent.idx")); !errors.Is(err, ErrBadIndex) {
		t.Errorf("CheckIndex on a missing file = %v, want ErrBadIndex", err)
	}
}

func TestUsageTotalsTheDataDirectory(t *testing.T) {
	d, err := New(filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	db, logs, err := d.Usage()
	if err != nil || db != 0 || logs != 0 {
		t.Fatalf("a fresh data dir reports db=%d files=%d (%v), want zeros", db, logs, err)
	}

	if err := os.WriteFile(d.DBPath(), make([]byte, 4096), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(d.DBPath()+"-wal", make([]byte, 1024), 0o600); err != nil {
		t.Fatal(err)
	}
	id := NewULID()
	sub, err := d.SubmissionDir(id)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(sub, 0o750); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteAtomic(filepath.Join(sub, "log.txt"), strings.NewReader(strings.Repeat("x", 300))); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteAtomic(filepath.Join(sub, "log.idx"), strings.NewReader(strings.Repeat("y", 40))); err != nil {
		t.Fatal(err)
	}

	db, logs, err = d.Usage()
	if err != nil {
		t.Fatal(err)
	}
	if db != 4096+1024 {
		t.Errorf("database usage = %d, want %d (app.db plus its WAL)", db, 4096+1024)
	}
	if logs != 340 {
		t.Errorf("files usage = %d, want 340", logs)
	}
}
