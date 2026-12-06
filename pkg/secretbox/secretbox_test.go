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
	if !IsSealed(sealed) || strings.Contains(sealed, "hunter2") {
		t.Fatalf("value not encrypted: %q", sealed)
	}
	if b.Seal(sealed) != sealed {
		t.Fatal("double encryption")
	}
	if b.Seal("hunter2") == sealed {
		t.Fatal("nonce reuse: same ciphertext twice")
	}
	plain, err := b.Open(sealed)
	if err != nil || plain != "hunter2" {
		t.Fatalf("open: %q %v", plain, err)
	}
	if v, _ := b.Open("not encrypted"); v != "not encrypted" {
		t.Fatal("plain values must pass through")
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
