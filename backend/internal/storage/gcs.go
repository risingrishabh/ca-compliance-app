package storage

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// GCSEncryptedStore stores AES-256-GCM encrypted objects in Google Cloud Storage (asia-south1 Mumbai)
// via the GCS JSON API v1, authenticating with GCE VM metadata server or GCS_ACCESS_TOKEN.
type GCSEncryptedStore struct {
	bucket      string
	prefix      string
	endpoint    string
	gcm         cipher.AEAD
	httpClient  *http.Client
	tokenSource func(ctx context.Context) (string, error)
}

type GCSConfig struct {
	Bucket      string
	Prefix      string
	Endpoint    string // Defaults to https://storage.googleapis.com; overridable for emulators/tests
	EncKey      []byte
	TokenSource func(ctx context.Context) (string, error)
}

func NewGCSEncryptedStore(cfg GCSConfig) (*GCSEncryptedStore, error) {
	if strings.TrimSpace(cfg.Bucket) == "" {
		return nil, errors.New("GCS bucket name is required")
	}
	if len(cfg.EncKey) != 32 {
		return nil, errors.New("encryption key must be 32 bytes for AES-256-GCM")
	}
	block, err := aes.NewCipher(cfg.EncKey)
	if err != nil {
		return nil, fmt.Errorf("init aes cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("init gcm: %w", err)
	}
	endpoint := strings.TrimRight(cfg.Endpoint, "/")
	if endpoint == "" {
		endpoint = "https://storage.googleapis.com"
	}
	ts := cfg.TokenSource
	if ts == nil {
		ts = defaultGCSTokenSource
	}
	return &GCSEncryptedStore{
		bucket:      cfg.Bucket,
		prefix:      strings.Trim(cfg.Prefix, "/"),
		endpoint:    endpoint,
		gcm:         gcm,
		httpClient:  &http.Client{Timeout: 60 * time.Second},
		tokenSource: ts,
	}, nil
}

func (s *GCSEncryptedStore) objectName(key string) (string, error) {
	if key == "" || strings.HasPrefix(key, "/") || strings.Contains(key, "..") {
		return "", fmt.Errorf("invalid storage key %q", key)
	}
	if s.prefix == "" {
		return key, nil
	}
	return s.prefix + "/" + key, nil
}

func (s *GCSEncryptedStore) Put(ctx context.Context, key string, r io.Reader) (PutResult, error) {
	objName, err := s.objectName(key)
	if err != nil {
		return PutResult{}, err
	}
	plaintext, err := io.ReadAll(r)
	if err != nil {
		return PutResult{}, fmt.Errorf("read payload: %w", err)
	}
	sum := sha256.Sum256(plaintext)

	nonce := make([]byte, s.gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return PutResult{}, fmt.Errorf("generate nonce: %w", err)
	}
	ciphertext := s.gcm.Seal(nonce, nonce, plaintext, []byte(key))

	uploadURL := fmt.Sprintf("%s/upload/storage/v1/b/%s/o?uploadType=media&name=%s",
		s.endpoint, url.PathEscape(s.bucket), url.QueryEscape(objName))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, uploadURL, bytes.NewReader(ciphertext))
	if err != nil {
		return PutResult{}, err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	if err := s.applyAuth(ctx, req); err != nil {
		return PutResult{}, err
	}

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return PutResult{}, fmt.Errorf("gcs put failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return PutResult{}, fmt.Errorf("gcs put http %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	return PutResult{
		StorageKey: key,
		SizeBytes:  int64(len(plaintext)),
		SHA256Hex:  hex.EncodeToString(sum[:]),
	}, nil
}

func (s *GCSEncryptedStore) Get(ctx context.Context, key string) ([]byte, error) {
	objName, err := s.objectName(key)
	if err != nil {
		return nil, err
	}
	getURL := fmt.Sprintf("%s/storage/v1/b/%s/o/%s?alt=media",
		s.endpoint, url.PathEscape(s.bucket), url.PathEscape(objName))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, getURL, nil)
	if err != nil {
		return nil, err
	}
	if err := s.applyAuth(ctx, req); err != nil {
		return nil, err
	}

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("gcs get failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("gcs get http %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	nonceSize := s.gcm.NonceSize()
	if len(raw) < nonceSize {
		return nil, errors.New("corrupted encrypted object")
	}
	nonce, ciphertext := raw[:nonceSize], raw[nonceSize:]
	plaintext, err := s.gcm.Open(nil, nonce, ciphertext, []byte(key))
	if err != nil {
		return nil, fmt.Errorf("decrypt gcs object: %w", err)
	}
	return plaintext, nil
}

func (s *GCSEncryptedStore) Delete(ctx context.Context, key string) error {
	objName, err := s.objectName(key)
	if err != nil {
		return err
	}
	delURL := fmt.Sprintf("%s/storage/v1/b/%s/o/%s",
		s.endpoint, url.PathEscape(s.bucket), url.PathEscape(objName))
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, delURL, nil)
	if err != nil {
		return err
	}
	if err := s.applyAuth(ctx, req); err != nil {
		return err
	}
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("gcs delete failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound || (resp.StatusCode >= 200 && resp.StatusCode < 300) {
		return nil
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	return fmt.Errorf("gcs delete http %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
}

func (s *GCSEncryptedStore) applyAuth(ctx context.Context, req *http.Request) error {
	if s.tokenSource == nil {
		return nil
	}
	tok, err := s.tokenSource(ctx)
	if err != nil {
		return err
	}
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	return nil
}

func defaultGCSTokenSource(ctx context.Context) (string, error) {
	if tok := strings.TrimSpace(os.Getenv("GCS_ACCESS_TOKEN")); tok != "" {
		return tok, nil
	}
	// Fetch short-lived access token from GCE Metadata Server when running on GCP Mumbai VMs
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		"http://metadata.google.internal/computeMetadata/v1/instance/service-accounts/default/token", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Metadata-Flavor", "Google")
	c := &http.Client{Timeout: 5 * time.Second}
	resp, err := c.Do(req)
	if err != nil {
		return "", fmt.Errorf("fetch GCE metadata token (or set GCS_ACCESS_TOKEN): %w", err)
	}
	defer resp.Body.Close()
	var tokResp struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&tokResp); err != nil {
		return "", err
	}
	return tokResp.AccessToken, nil
}
