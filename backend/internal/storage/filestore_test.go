package storage

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestLocalEncryptedStoreRoundTrip(t *testing.T) {
	dir := t.TempDir()
	key := bytes.Repeat([]byte{0x42}, 32)
	store, err := NewLocalEncryptedStore(dir, key)
	if err != nil {
		t.Fatalf("new store: %v", err)
	}

	plaintext := []byte("Confidential GSTR-2B JSON with GSTIN 27AAACA1234A1Z5")
	res, err := store.Put(context.Background(), "company-1/2026-27/gstr2b.json", bytes.NewReader(plaintext))
	if err != nil {
		t.Fatalf("put: %v", err)
	}
	if res.SizeBytes != int64(len(plaintext)) || len(res.SHA256Hex) != 64 {
		t.Fatalf("unexpected put metadata: %+v", res)
	}

	// Verify file on disk is actually encrypted (does not contain plaintext)
	rawDisk, err := os.ReadFile(filepath.Join(dir, "company-1", "2026-27", "gstr2b.json"))
	if err != nil {
		t.Fatalf("read disk file: %v", err)
	}
	if bytes.Contains(rawDisk, []byte("27AAACA1234A1Z5")) {
		t.Fatalf("plaintext leaked onto disk without encryption")
	}

	got, err := store.Get(context.Background(), "company-1/2026-27/gstr2b.json")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if !bytes.Equal(got, plaintext) {
		t.Fatalf("round-trip mismatch: got %q", got)
	}

	// Verify path traversal is rejected
	if _, err := store.Put(context.Background(), "../escape.txt", bytes.NewReader(plaintext)); err == nil {
		t.Fatalf("expected path traversal rejection")
	}
}
