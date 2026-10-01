package store

import (
	"context"
	"errors"
	"testing"
)

// TestSignatureByKey is task 11.12 in the store: a line's sixteen hex
// digits find its signature, with how many reports and lines have it; an
// unknown, malformed or shared prefix finds none.
func TestSignatureByKey(t *testing.T) {
	ctx := context.Background()
	db := openTemp(t)
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"01A", "01B"} {
		if err := db.InsertSubmission(ctx, NewSubmission{ID: id, UploadedAt: 1, OriginalName: id, ContainerType: "text", SHA256: "sha-" + id, Platform: "android"}); err != nil {
			t.Fatal(err)
		}
	}
	const (
		line  = "0123456789abcdef0123456789abcdef01234567"
		twinA = "fedcba9876543210aaaaaaaaaaaaaaaaaaaaaaaa" // two signatures sharing the
		twinB = "fedcba9876543210bbbbbbbbbbbbbbbbbbbbbbbb" // sixteen digits of a key
	)
	sig := func(hash string, count int) SignatureOcc {
		return SignatureOcc{Hash: hash, Level: "W", Tag: "JobRunner", Normalized: "Failing after <n> attempts", Sample: "Failing after 3 attempts", Count: count, FirstLine: 10}
	}
	if err := db.WriteAnalysis(ctx, "01A", &Analysis{Signatures: []SignatureOcc{sig(line, 2), sig(twinA, 1)}}); err != nil {
		t.Fatal(err)
	}
	if err := db.WriteAnalysis(ctx, "01B", &Analysis{Signatures: []SignatureOcc{sig(line, 3), sig(twinB, 1)}}); err != nil {
		t.Fatal(err)
	}
	var want int64
	if err := db.r.QueryRowContext(ctx, `SELECT id FROM signatures WHERE hash = ?`, line).Scan(&want); err != nil {
		t.Fatal(err)
	}
	ref, err := db.SignatureByKey(ctx, line[:16])
	if err != nil || ref.ID != want || ref.Reports != 2 || ref.Lines != 5 {
		t.Fatalf("SignatureByKey = %+v, %v; want id %d in 2 reports, 5 lines", ref, err, want)
	}
	for _, key := range []string{twinA[:16], "1111111111111111", "0123", "0123456789ABCDEF", "zz23456789abcdef"} {
		if ref, err := db.SignatureByKey(ctx, key); !errors.Is(err, ErrNotFound) {
			t.Errorf("SignatureByKey(%q) = %+v, %v; want ErrNotFound", key, ref, err)
		}
	}
}
