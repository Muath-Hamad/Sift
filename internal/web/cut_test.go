package web

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"

	"github.com/Muath-Hamad/sift/internal/parse"
)

// TestLinesAPIShowsACutEntryTail (task 9.2): the tail of an entry cut at
// parse.MaxEntryLines comes back as a continued item with the entry's
// level, tag and time and its own fold count, and the level filter that
// shows the entry shows its tail too.
func TestLinesAPIShowsACutEntryTail(t *testing.T) {
	raw, err := os.ReadFile("../../testdata/android/debuglog-mock-5.24.7.40.txt")
	if err != nil {
		t.Fatal(err)
	}
	i := bytes.Index(raw, []byte("========= LOGGER ==========\n"))
	var b bytes.Buffer
	b.Write(raw[:i+len("========= LOGGER ==========\n")])
	b.WriteString("[5.24.7.37] [9361 ] 2024-10-23 13:02:28.702 GMT+03:00 E HugeStack: java.lang.RuntimeException: boom\n")
	const frames = 4999
	for k := 0; k < frames; k++ {
		b.WriteString("\tat org.foo.Bar.baz(Bar.java:1)\n")
	}
	b.WriteString("[5.24.7.37] [main ] 2024-10-23 13:02:29.000 GMT+03:00 I ApplicationContext: onCreate()\n")

	s, c := newPipelineServer(t)
	body, ctype := multipartUpload(t, "", map[string][]byte{"huge.txt": b.Bytes()})
	res := postUpload(t, s, c, body, ctype, map[string]string{"HX-Request": "true", "Accept": "application/json"})
	var out []struct{ ID string }
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil || len(out) != 1 {
		t.Fatalf("upload: %v %+v", err, out)
	}
	if sub := waitReady(t, s, out[0].ID); sub.ParseStatus != "ready" {
		t.Fatalf("status %s: %s", sub.ParseStatus, sub.ParseError)
	}
	id := out[0].ID
	tailLine := 669 + parse.MaxEntryLines
	win, code := getLines(t, s, c, id, "section=logger&line="+itoaT(tailLine))
	if code != 200 || len(win.Lines) == 0 || win.Lines[0].N != tailLine {
		t.Fatalf("window at the tail: %d %+v", code, win)
	}
	tail := win.Lines[0]
	if !tail.Cont || tail.Lvl != "E" || tail.Tag != "HugeStack" || tail.TS == "" || tail.Thr != "9361" || tail.Stack != frames-parse.MaxEntryLines {
		t.Errorf("the tail item = %+v; want cont, level E, the tag, a time, the thread and %d folded frames", tail, frames-parse.MaxEntryLines)
	}
	head, _ := getLines(t, s, c, id, "section=logger&line=669")
	if len(head.Lines) == 0 || head.Lines[0].Cont || head.Lines[0].Stack != parse.MaxEntryLines-1 {
		t.Errorf("the head item = %+v", head.Lines)
	}
	if e, _ := getLines(t, s, c, id, "section=logger&levels=E"); e.Matched != 2 {
		t.Errorf("levels=E matched %d, want the head and its tail", e.Matched)
	}
}
