package storage

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// FileStore abstracts encrypted local storage (offline mode) and cloud object storage (web mode).
type FileStore interface {
	Put(ctx context.Context, key string, r io.Reader) (PutResult, error)
	Get(ctx context.Context, key string) ([]byte, error)
	Delete(ctx context.Context, key string) error
}

type PutResult struct {
	StorageKey string
	SizeBytes  int64
	SHA256Hex  string
}

// LocalEncryptedStore encrypts every stored file at rest using AES-256-GCM.
type LocalEncryptedStore struct {
	baseDir string
	gcm     cipher.AEAD
}

func NewLocalEncryptedStore(baseDir string, key []byte) (*LocalEncryptedStore, error) {
	if len(key) != 32 {
		return nil, errors.New("encryption key must be 32 bytes for AES-256-GCM")
	}
	if err := os.MkdirAll(baseDir, 0o700); err != nil {
		return nil, fmt.Errorf("create vault dir: %w", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("init aes cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("init gcm: %w", err)
	}
	return &LocalEncryptedStore{baseDir: baseDir, gcm: gcm}, nil
}

func (s *LocalEncryptedStore) Put(_ context.Context, key string, r io.Reader) (PutResult, error) {
	cleanPath, err := s.resolveSafePath(key)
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

	if err := os.MkdirAll(filepath.Dir(cleanPath), 0o700); err != nil {
		return PutResult{}, fmt.Errorf("create subdir: %w", err)
	}
	if err := os.WriteFile(cleanPath, ciphertext, 0o600); err != nil {
		return PutResult{}, fmt.Errorf("write encrypted file: %w", err)
	}
	return PutResult{
		StorageKey: key,
		SizeBytes:  int64(len(plaintext)),
		SHA256Hex:  hex.EncodeToString(sum[:]),
	}, nil
}

func (s *LocalEncryptedStore) Get(_ context.Context, key string) ([]byte, error) {
	cleanPath, err := s.resolveSafePath(key)
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(cleanPath)
	if err != nil {
		return nil, fmt.Errorf("read encrypted file: %w", err)
	}
	nonceSize := s.gcm.NonceSize()
	if len(raw) < nonceSize {
		return nil, errors.New("corrupted encrypted object")
	}
	nonce, ciphertext := raw[:nonceSize], raw[nonceSize:]
	plaintext, err := s.gcm.Open(nil, nonce, ciphertext, []byte(key))
	if err != nil {
		return nil, fmt.Errorf("decrypt file: %w", err)
	}
	return plaintext, nil
}

func (s *LocalEncryptedStore) Delete(_ context.Context, key string) error {
	cleanPath, err := s.resolveSafePath(key)
	if err != nil {
		return err
	}
	return os.Remove(cleanPath)
}

func (s *LocalEncryptedStore) resolveSafePath(key string) (string, error) {
	if key == "" || strings.HasPrefix(key, "/") || strings.Contains(key, "..") {
		return "", fmt.Errorf("invalid storage key %q", key)
	}
	absBase, err := filepath.Abs(s.baseDir)
	if err != nil {
		return "", err
	}
	target := filepath.Join(absBase, filepath.FromSlash(key))
	if !strings.HasPrefix(target, absBase+string(filepath.Separator)) {
		return "", fmt.Errorf("storage key escapes base dir")
	}
	return target, nil
}
