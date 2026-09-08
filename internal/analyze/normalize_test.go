package analyze

import (
	"os"
	"strings"
	"testing"

	"github.com/Muath-Hamad/sift/internal/parse"
	"github.com/Muath-Hamad/sift/internal/parse/android"
)

// TestNormalize is the 5.1 acceptance table plus one case per §8.1 step.
func TestNormalize(t *testing.T) {
	cases := []struct{ in, want string }{
		// the acceptance: the integer step runs before the hex step
		{"Processing message with timestamp 1633456272103 from ********-****-****-****-**********7c",
			"Processing message with timestamp <n> from <scrub>"},
		{"Loaded 32 conversations in 87 ms", "Loaded <n> conversations in <dur>"},
		// step 1
		{"sent to a...@... via ***.com", "sent to <email> via <domain>"},
		// step 2
		{"[JOB::b8e2c4d6-1a3f-4b5c-9d7e-2f4a6b8c0d1e] Downloading attachment for message 1204, part 3",
			"[<job>] Downloading attachment for message <n>, part <n>"},
		{"Sending message 1205 to RecipientId::42 (sealed sender)", "Sending message <n> to <recipient> (sealed sender)"},
		{"Attachment [b8e2c4d6-1a3f-4b5c-9d7e-2f4a6b8c0d1e] stored", "Attachment <uuid> stored"},
		// step 3: every unit, with and without the space
		{"took 5s, 12 sec, 3 min, 2h, 250ms", "took <dur>, <dur>, <dur>, <dur>, <dur>"},
		// step 4: decimals
		{"ratio 0.75 over 3 items", "ratio <n> over <n> items"},
		// step 5: a hex blob survives step 4 only if it has a letter
		{"session 3f2a9c1b08 opened; 123456 plain", "session <hex> opened; <n> plain"},
		// step 6
		{"  many   spaces\tand\ttabs  ", "many spaces and tabs"},
	}
	for _, c := range cases {
		if got := Normalize(c.in); got != c.want {
			t.Errorf("Normalize(%q)\n got %q\nwant %q", c.in, got, c.want)
		}
	}
	// two different job ids collapse to one signature
	a := Normalize("[JOB::b8e2c4d6-1a3f-4b5c-9d7e-2f4a6b8c0d1e] Downloading attachment for message 1204, part 3")
	b := Normalize("[JOB::c9f3d5e7-2b4a-4c6d-8e9f-3a5b7c9d1e2f] Downloading attachment for message 77, part 1")
	if a != b {
		t.Errorf("different job ids should share a signature: %q vs %q", a, b)
	}
	if h1, h2 := Hash("I", "AttachmentDownloadJob", a), Hash("W", "AttachmentDownloadJob", a); h1 == h2 {
		t.Error("level is part of the signature identity")
	}
	// the cap is 512 bytes on a rune boundary
	long := strings.Repeat("é", 300)
	if got := Normalize(long); len(got) > maxNormalized || !strings.HasSuffix(got, "é") {
		t.Errorf("cap: len=%d", len(got))
	}
}

// TestExceptionSignatureOnMock: the mock's last exception entry (the
// RateLimit trace at line 970) takes the §8.1 exception form, located at
// the top app frame — JobRunner.run, the only frame under the app's
// package that ProGuard left readable in the fork.
func TestExceptionSignatureOnMock(t *testing.T) {
	f, err := os.Open("../../testdata/android/debuglog-mock-5.24.7.40.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	reg := parse.NewRegistry()
	if err := android.Register(reg, android.Options{AppPrefix: "org.thoughtcrime.securesms"}); err != nil {
		t.Fatal(err)
	}
	p, _ := reg.Parser(parse.Android)
	var exc *parse.Entry
	if _, err := p.Parse(f, parse.EntryFunc(func(e *parse.Entry) error {
		if len(e.ExceptionChain) > 0 {
			cp := *e
			exc = &cp
		}
		return nil
	})); err != nil {
		t.Fatal(err)
	}
	if exc == nil {
		t.Fatal("no entry with an exception chain in the mock")
	}
	got, isExc := Signature(exc)
	want := "exc: org.whispersystems.signalservice.api.push.exceptions.RateLimitException @ org.thoughtcrime.securesms.jobmanager.JobRunner.run"
	if !isExc || got != want {
		t.Errorf("signature\n got %q\nwant %q", got, want)
	}
	if exc.LineStart() != 970 {
		t.Errorf("exception entry starts at line %d, want 970", exc.LineStart())
	}
}

// TestNormalizeIOSScrubShapes (task 5.2i): each shape the iOS scrubber
// leaves (anatomy §8) becomes a token, so the lines that differ only by a
// scrubbed value share a signature. Each case is a line of the mock or of
// the owner's samples.
func TestNormalizeIOSScrubShapes(t *testing.T) {
	cases := []struct{ in, want string }{
		// mock L315 and 35 more like it: one signature, not one per recipient
		{"unexpected unparseable recipientId: xxxx-xx-xx-xxx40f", "unexpected unparseable recipientId: <uuid>"},
		{"unexpected unparseable recipientId: xxxx-xx-xx-xxxF1D", "unexpected unparseable recipientId: <uuid>"},
		// mock L5: a container path component
		{"Creating directory at: /private/var/mobile/Containers/Shared/AppGroup/xxxx-xx-xx-xxx402/transfer", "Creating directory at: /private/var/mobile/Containers/Shared/AppGroup/<uuid>/transfer"},
		// mock L176: a profile key digest after the id, and a request id in brackets
		{"identified, ID GET v1/profile/xxxx-xx-xx-xxx7ee/…77c, […742] Making request", "identified, ID GET v1/profile/<uuid>/<hex>, [<hex>] Making request"},
		// mock L586: a group id
		{"groupId: g…8Lc=", "groupId: g<key>"},
		// mock L551: binary data inside the header dump
		{"authorization: Basic <12…>", "authorization: Basic <data>"},
		// mock L238: the dotted-number rule, which also eats app versions
		{`Skipping; lastAppVersion: Optional("x.x.x.2"), currentAppVersion4: x.x.x.2.`, `Skipping; lastAppVersion: Optional("<dotted>"), currentAppVersion4: <dotted>.`},
		// mock L133: a push token
		{"Fetched pushToken: [ READACTED 23...23 ], voipToken: nil", "Fetched pushToken: <token>, voipToken: nil"},
		// the Android shapes are untouched
		{"Job failed JOB::abc-123 for RecipientId::42 after 1633456272103", "Job failed <job> for <recipient> after <n>"},
	}
	for _, c := range cases {
		if got := Normalize(c.in); got != c.want {
			t.Errorf("Normalize(%q)\n got %q\nwant %q", c.in, got, c.want)
		}
	}
}

// TestSignatureFallsBackToTheFirstFrame (task 7.6): an exception entry
// whose parser found no app frame is located at the first "at X(" frame,
// and one with no frame at all at nothing.
func TestSignatureFallsBackToTheFirstFrame(t *testing.T) {
	e := &parse.Entry{
		Msg:            "Job failed",
		ExceptionChain: []string{"java.io.IOException"},
		Lines: []parse.Line{
			{Text: "[1] [main] 13:10:04.517 W AttachmentDownloadJob: Job failed"},
			{Text: "java.io.IOException: boom"},
			{Text: "\tat org.thoughtcrime.securesms.jobs.AttachmentDownloadJob.retrieveAttachment(AttachmentDownloadJob.java:301)"},
			{Text: "\tat java.lang.Thread.run(Thread.java:923)"},
		},
	}
	if got, isExc := Signature(e); !isExc || got != "exc: java.io.IOException @ org.thoughtcrime.securesms.jobs.AttachmentDownloadJob.retrieveAttachment" {
		t.Errorf("Signature = %q, %v", got, isExc)
	}
	e.Lines = e.Lines[:2]
	if got, _ := Signature(e); got != "exc: java.io.IOException" {
		t.Errorf("Signature without frames = %q", got)
	}
}
