package secretbox

import (
	"strings"
	"testing"
)

func TestSealOpen(t *testing.T) {
	dir := t.TempDir()
	b, err := LoadOrCreate(dir)
	if err != nil {
		t.Fatal(err)
	}
	sealed := b.Seal("hunter2")
	if !strings.HasPrefix(sealed, "enc:v1:") || strings.Contains(sealed, "hunter2") {
		t.Fatalf("value not encrypted: %q", sealed)
	}
	// Users may enter text that looks encrypted, even a copy of real one.
	for _, text := range []string{"enc:v1:", "enc:v1:zzz", sealed} {
		again := b.Seal(text)
		if got, err := b.Open(again); again == text || err != nil || got != text {
			t.Fatalf("%q became %q (%v)", text, got, err)
		}
	}
	if b.Seal("hunter2") == sealed {
		t.Fatal("nonce reuse: same ciphertext twice")
	}
	plain, err := b.Open(sealed)
	if err != nil || plain != "hunter2" {
		t.Fatalf("open: %q %v", plain, err)
	}
	// Version 0.1.0 did not encrypt such text, so it is in the database as it is.
	for _, text := range []string{"not encrypted", "", "enc:v1:", "enc:v1:zzz", "enc:v1:not base64!", "enc:v1:dG9vIHNob3J0"} {
		if v, err := b.Open(text); err != nil || v != text {
			t.Fatalf("plain value %q became %q (%v)", text, v, err)
		}
	}

	// The key is persisted and reused.
	b2, _ := LoadOrCreate(dir)
	if v, err := b2.Open(sealed); err != nil || v != "hunter2" {
		t.Fatalf("reloaded key cannot decrypt: %v", err)
	}
	// A different key cannot.
	other, _ := LoadOrCreate(t.TempDir())
	if _, err := other.Open(sealed); err == nil {
		t.Fatal("wrong key decrypted the value")
	}
}
