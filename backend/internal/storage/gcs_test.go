package storage

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestGCSEncryptedStoreRoundTrip(t *testing.T) {
	var mu sync.Mutex
	objects := map[string][]byte{}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodPost:
			name := r.URL.Query().Get("name")
			raw, _ := io.ReadAll(r.Body)
			objects[name] = raw
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"name":"` + name + `"}`))
		case http.MethodGet:
			idx := strings.Index(r.URL.Path, "/o/")
			name := r.URL.Path[idx+3:]
			raw, ok := objects[name]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(raw)
		case http.MethodDelete:
			idx := strings.Index(r.URL.Path, "/o/")
			name := r.URL.Path[idx+3:]
			delete(objects, name)
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()

	key := bytes.Repeat([]byte("k"), 32)
	store, err := NewGCSEncryptedStore(GCSConfig{
		Bucket:   "ca-compliance-mumbai",
		Prefix:   "vault",
		Endpoint: srv.URL,
		EncKey:   key,
		TokenSource: func(_ context.Context) (string, error) {
			return "test-token", nil
		},
	})
	if err != nil {
		t.Fatalf("NewGCSEncryptedStore failed: %v", err)
	}

	plain := []byte("CONFIDENTIAL PAN AAACN1234A GSTR-1 FILING")
	res, err := store.Put(context.Background(), "companies/1/gstr1.json", bytes.NewReader(plain))
	if err != nil {
		t.Fatalf("Put failed: %v", err)
	}
	if res.SizeBytes != int64(len(plain)) {
		t.Fatalf("expected size %d, got %d", len(plain), res.SizeBytes)
	}

	// Verify stored bytes in GCS bucket are encrypted (do not contain plaintext)
	mu.Lock()
	rawStored := objects["vault/companies/1/gstr1.json"]
	mu.Unlock()
	if bytes.Contains(rawStored, []byte("AAACN1234A")) {
		t.Fatalf("expected GCS object to be encrypted at rest")
	}

	got, err := store.Get(context.Background(), "companies/1/gstr1.json")
	if err != nil {
		t.Fatalf("Get failed: %v", err)
	}
	if !bytes.Equal(got, plain) {
		t.Fatalf("decrypted mismatch: got %q, want %q", string(got), string(plain))
	}

	if err := store.Delete(context.Background(), "companies/1/gstr1.json"); err != nil {
		t.Fatalf("Delete failed: %v", err)
	}
	if _, err := store.Get(context.Background(), "companies/1/gstr1.json"); err == nil {
		t.Fatalf("expected error after Delete")
	}
}
