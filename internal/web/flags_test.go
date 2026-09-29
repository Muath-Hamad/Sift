package web

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestHeaderFlagsAreWords (task 9.10, N20): the header used to show the
// parser's flag tokens — `time_unresolved` beside "(UTC+0)" — as badges;
// each now says what it means, with the token kept in the title.
func TestHeaderFlagsAreWords(t *testing.T) {
	for f, want := range map[string]string{
		"time_unresolved": "time zone unknown, shown as UTC", "logcat_missing": "no LOGCAT section",
		"blocked_threads_present": "blocked threads reported", "some_new_flag": "some new flag",
	} {
		if got := flagText(f); got != want {
			t.Errorf("flagText(%q) = %q, want %q", f, got, want)
		}
	}

	s, c := newPipelineServer(t)
	// no SYSINFO, no LOGCAT, a zone abbreviation nobody knows: two flags
	log := "===== LOGGER =====\n[5.24.7] [main ] 2021-10-05 13:19:40.455 XYZ I A: b\n[5.24.7] [main ] 2021-10-05 13:19:41.455 XYZ I A: c\n"
	body, ctype := multipartUpload(t, "", map[string][]byte{"flags.txt": []byte(log)})
	res := postUpload(t, s, c, body, ctype, map[string]string{"HX-Request": "true", "Accept": "application/json"})
	var out []struct{ ID string }
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil || len(out) != 1 {
		t.Fatalf("upload: %v %+v", err, out)
	}
	if sub := waitReady(t, s, out[0].ID); sub.ParseStatus != "ready" {
		t.Fatalf("status %s: %s", sub.ParseStatus, sub.ParseError)
	}
	page := readBody(do(t, s, "GET", "/submissions/"+out[0].ID, opts{cookie: c}))
	for _, want := range []string{
		`<span class="badge badge-count" title="time_unresolved">time zone unknown, shown as UTC</span>`,
		`<span class="badge badge-count" title="logcat_missing">no LOGCAT section</span>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the header lacks %s", want)
		}
	}
	if strings.Contains(page, ">time_unresolved<") || strings.Contains(page, ">logcat_missing<") {
		t.Error("a raw flag token is still shown as a badge")
	}
}
