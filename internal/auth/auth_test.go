package auth

import (
	"path/filepath"
	"testing"
)

func TestPasswordAndBox(t *testing.T) {
	h := HashPassword("correct horse")
	if !CheckPassword(h, "correct horse") || CheckPassword(h, "wrong") || CheckPassword("", "") {
		t.Fatal("password check is wrong")
	}
	p := filepath.Join(t.TempDir(), "k")
	a, err := OpenBox(p)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := OpenBox(p)
	sealed := a.Seal("s3cret")
	if got, err := b.Open(sealed); err != nil || got != "s3cret" {
		t.Fatal(got, err)
	}
	sealed[len(sealed)-1] ^= 1
	if _, err := b.Open(sealed); err == nil {
		t.Fatal("tampered secret accepted")
	}
}
