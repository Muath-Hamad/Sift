package files

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRetraceRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), RetraceFile)
	w, err := NewRetraceWriter(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Line(5, "at org.signal.Foo.run(Foo.java:12)"); err != nil {
		t.Fatal(err)
	}
	if err := w.Line(9, "org.signal.UpdateException: boom"); err != nil {
		t.Fatal(err)
	}
	if err := w.Line(9, "again"); err == nil {
		t.Error("a line out of order was accepted")
	}
	if err := w.Line(0, "zero"); err == nil {
		t.Error("line 0 was accepted")
	}
	w.Tag(RetraceTag{Version: "5.24.7.40", Tag: "g7", Name: "UpdateApkJob"})
	w.Tag(RetraceTag{Version: "5.24.7.37", Tag: "g7", Name: "BaseJob"})
	w.Tag(RetraceTag{Version: "v", Tag: "t", Name: strings.Repeat("n", 256)}) // too long to store
	w.EntryTag(5, "BaseJob")
	w.EntryTag(7, strings.Repeat("n", 256)) // too long to store
	w.EntryTag(0, "Zero")                   // no line 0
	if err := w.Section(3, "at org.signal.Foo.run(Foo.java:12)\n"); err != nil {
		t.Fatal(err)
	}
	if l, tg, s := w.Count(); l != 2 || tg != 3 || s != 1 {
		t.Errorf("Count = %d, %d, %d; want 2, 3, 1", l, tg, s)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("the sidecar appeared before Finish")
	}
	if err := w.Finish(); err != nil {
		t.Fatal(err)
	}
	if err := w.Finish(); err == nil {
		t.Error("a second Finish succeeded")
	}
	w.Abort() // after Finish: nothing to do

	rt, err := OpenRetrace(path)
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	if rt.Lines() != 2 {
		t.Errorf("Lines = %d", rt.Lines())
	}
	for n, want := range map[int]string{5: "at org.signal.Foo.run(Foo.java:12)", 9: "org.signal.UpdateException: boom"} {
		got, ok, err := rt.Line(n)
		if err != nil || !ok || got != want {
			t.Errorf("Line(%d) = %q, %v, %v", n, got, ok, err)
		}
	}
	for _, n := range []int{1, 6, 10} {
		if _, ok, _ := rt.Line(n); ok {
			t.Errorf("Line(%d) changed", n)
		}
	}
	if name, ok := rt.Tag("5.24.7.40", "g7"); !ok || name != "UpdateApkJob" {
		t.Errorf("Tag = %q, %v", name, ok)
	}
	if name, _ := rt.Tag("5.24.7.37", "g7"); name != "BaseJob" {
		t.Errorf("the other version's tag = %q", name)
	}
	if _, ok := rt.Tag("v", "t"); ok {
		t.Error("a tag past 255 bytes was stored")
	}
	if name, ok := rt.EntryTag(5); !ok || name != "BaseJob" {
		t.Errorf("EntryTag(5) = %q, %v", name, ok)
	}
	for _, n := range []int{0, 6, 7} {
		if _, ok := rt.EntryTag(n); ok {
			t.Errorf("EntryTag(%d) found", n)
		}
	}
	if body, ok, err := rt.Section(3); err != nil || !ok || !strings.HasPrefix(body, "at org.signal") {
		t.Errorf("Section(3) = %q, %v, %v", body, ok, err)
	}
	if _, ok, _ := rt.Section(4); ok {
		t.Error("Section(4) found")
	}
}

func TestRetraceAbortLeavesNothing(t *testing.T) {
	dir := t.TempDir()
	w, err := NewRetraceWriter(filepath.Join(dir, RetraceFile))
	if err != nil {
		t.Fatal(err)
	}
	_ = w.Line(1, "x")
	w.Abort()
	w.Abort()
	if ents, _ := os.ReadDir(dir); len(ents) != 0 {
		t.Errorf("Abort left %d files", len(ents))
	}
}

func TestOpenRetraceRefusesDamage(t *testing.T) {
	dir := t.TempDir()
	if _, err := OpenRetrace(filepath.Join(dir, "none")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a missing sidecar: %v", err)
	}
	good := filepath.Join(dir, "good")
	w, _ := NewRetraceWriter(good)
	_ = w.Line(1, "abc")
	w.Tag(RetraceTag{Version: "1", Tag: "a", Name: "B"})
	w.EntryTag(1, "C")
	_ = w.Section(0, "body")
	if err := w.Finish(); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(good)
	cases := map[string][]byte{
		"short":         b[:10],
		"not ours":      append([]byte("NOTSIFT!"), b[8:]...),
		"tables cut":    b[:retraceHeaderSize+4],
		"blob past end": func() []byte { c := append([]byte{}, b...); c[24] = 0xFF; return c }(),
		"tag cut":       func() []byte { c := append([]byte{}, b...); c[16] = 9; return c }(),
		"section count": func() []byte { c := append([]byte{}, b...); c[20] = 0; return c }(),
		"entry cut":     func() []byte { c := append([]byte{}, b...); c[28] = 9; return c }(),
	}
	for name, data := range cases {
		p := filepath.Join(dir, strings.ReplaceAll(name, " ", "-"))
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := OpenRetrace(p); err == nil {
			t.Errorf("%s: opened", name)
		}
	}
	// a text whose record points past the blob reads as an error, not a panic
	c := append([]byte{}, b...)
	c[retraceHeaderSize+8] = 0xFF // line 1's length
	p := filepath.Join(dir, "long-text")
	_ = os.WriteFile(p, c, 0o600)
	rt, err := OpenRetrace(p)
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	if _, _, err := rt.Line(1); err == nil {
		t.Error("a line past the blob was read")
	}
	c = append([]byte{}, b...)
	// the section record sits after the line record, the tag and the entry tag
	secAt := retraceHeaderSize + retraceRecSize + 1 + 1 + 1 + 1 + 1 + 1 + 4 + 1 + 1
	c[secAt+8] = 0xFF
	p = filepath.Join(dir, "long-section")
	_ = os.WriteFile(p, c, 0o600)
	rt2, err := OpenRetrace(p)
	if err != nil {
		t.Fatal(err)
	}
	defer rt2.Close()
	if _, _, err := rt2.Section(0); err == nil {
		t.Error("a section past the blob was read")
	}
}

func TestMappingPath(t *testing.T) {
	d, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sha := strings.Repeat("ab", 32)
	p, err := d.MappingPath(sha)
	if err != nil || p != filepath.Join(d.MappingsDir(), sha+".txt") {
		t.Errorf("MappingPath = %q, %v", p, err)
	}
	for _, bad := range []string{"", "../x", strings.Repeat("AB", 32), strings.Repeat("a", 63)} {
		if _, err := d.MappingPath(bad); err == nil {
			t.Errorf("MappingPath(%q) accepted", bad)
		}
	}
}
