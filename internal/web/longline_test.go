package web

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Muath-Hamad/sift/internal/parse"
)

// TestLinesAPICutsAnOverLongLine (task 9.8, N12): the parser cuts a line
// of parse.MaxLine and over to LongLineText bytes and a marker; the lines
// API now serves it the same way, so a window over a 20 MB line is a few
// hundred kilobytes and answers in milliseconds, and the item carries the
// marker for the viewer to show. The raw file keeps every byte.
func TestLinesAPICutsAnOverLongLine(t *testing.T) {
	var b bytes.Buffer
	b.WriteString("===== SYSINFO =====\nTime : 1729677928403\n\n\n\n===== LOGGER =====\n")
	for i := 0; i < 50; i++ {
		b.WriteString("[5.24.7.37] [main ] 2024-10-23 13:02:28.702 GMT+03:00 I ApplicationContext: line before\n")
	}
	const long = 20 << 20
	b.WriteString("[5.24.7.37] [main ] 2024-10-23 13:02:28.800 GMT+03:00 I Huge: ")
	b.Write(bytes.Repeat([]byte("x"), long))
	b.WriteString("\n[5.24.7.37] [main ] 2024-10-23 13:02:28.900 GMT+03:00 I ApplicationContext: line after\n")

	s, c := newPipelineServer(t)
	body, ctype := multipartUpload(t, "", map[string][]byte{"long.txt": b.Bytes()})
	res := postUpload(t, s, c, body, ctype, map[string]string{"HX-Request": "true", "Accept": "application/json"})
	var out []struct{ ID string }
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil || len(out) != 1 {
		t.Fatalf("upload: %v %+v", err, out)
	}
	if sub := waitReady(t, s, out[0].ID); sub.ParseStatus != "ready" {
		t.Fatalf("status %s: %s", sub.ParseStatus, sub.ParseError)
	}
	id := out[0].ID

	start := time.Now()
	res = do(t, s, "GET", "/api/submissions/"+id+"/lines?section=logger&offset=0&limit=200", opts{cookie: c})
	raw := readBody(res)
	took := time.Since(start)
	if res.StatusCode != 200 {
		t.Fatalf("lines = %d", res.StatusCode)
	}
	if len(raw) > 512<<10 {
		t.Errorf("a window over a 20 MB line is %d bytes, want under 512 KB", len(raw))
	}
	if took > 500*time.Millisecond {
		t.Errorf("the window took %s, want well under half a second", took)
	}
	var win linesResponse
	if err := json.Unmarshal([]byte(raw), &win); err != nil {
		t.Fatal(err)
	}
	if win.Total != 52 || len(win.Lines) != 52 {
		t.Fatalf("total %d, %d items, want 52", win.Total, len(win.Lines))
	}
	it := win.Lines[50]
	marker := parse.LongLineMarker(len("[5.24.7.37] [main ] 2024-10-23 13:02:28.800 GMT+03:00 I Huge: ") + long)
	if it.Tag != "Huge" || !strings.HasSuffix(it.Msg, marker) || !strings.HasSuffix(it.Raw, marker) || len(it.Raw) > parse.LongLineText+len(marker) {
		t.Errorf("the long line's item: tag %q, msg tail %q, raw %d bytes; want the %d-byte head and %q", it.Tag, tail(it.Msg), len(it.Raw), parse.LongLineText, marker)
	}
	if it.N != 57 || win.Lines[51].Msg != "line after" {
		t.Errorf("the lines around the long one moved: %+v / %+v", it.N, win.Lines[51].Msg)
	}
	// the download still carries every byte
	res = do(t, s, "GET", "/submissions/"+id+"/download", opts{cookie: c})
	if n := len(readBody(res)); n != b.Len() {
		t.Errorf("download = %d bytes, want the raw %d", n, b.Len())
	}
}

func tail(s string) string {
	if len(s) > 60 {
		return "…" + s[len(s)-60:]
	}
	return s
}
