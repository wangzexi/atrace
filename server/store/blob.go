package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func (s *Store) blobPath(hash string) (string, error) {
	if len(hash) != 64 || strings.ToLower(hash) != hash {
		return "", fmt.Errorf("invalid SHA-256")
	}
	if _, err := hex.DecodeString(hash); err != nil {
		return "", fmt.Errorf("invalid SHA-256")
	}
	return filepath.Join(s.blobsDir, hash[:2], hash[2:4], hash), nil
}

// HasBlob checks the content-addressed file without modifying the archive.
func (s *Store) HasBlob(hash string) (bool, error) {
	p, err := s.blobPath(hash)
	if err != nil {
		return false, err
	}
	st, err := os.Stat(p)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return st.Mode().IsRegular(), nil
}

// PutBlob verifies the entire stream before atomically making it available.
func (s *Store) PutBlob(hash string, r io.Reader) (int64, error) {
	p, err := s.blobPath(hash)
	if err != nil {
		return 0, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err = os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		return 0, err
	}
	f, err := os.CreateTemp(filepath.Dir(p), ".upload-")
	if err != nil {
		return 0, err
	}
	defer os.Remove(f.Name())
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), r)
	if err == nil && hex.EncodeToString(h.Sum(nil)) != hash {
		err = fmt.Errorf("SHA-256 mismatch")
	}
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return 0, err
	}
	if err = os.Rename(f.Name(), p); err != nil {
		return 0, err
	}
	_, err = s.writer.Exec(`INSERT INTO blob(sha256,size_bytes) VALUES(?,?) ON CONFLICT(sha256) DO UPDATE SET size_bytes=excluded.size_bytes`, hash, n)
	return n, err
}

func (s *Store) OpenBlob(hash string) (*os.File, error) {
	p, err := s.blobPath(hash)
	if err != nil {
		return nil, err
	}
	return os.Open(p)
}

// blobUses counts the attachments, current and earlier, that hold a file.
func blobUses(ctx context.Context, tx *sql.Tx, hash string) (n int, err error) {
	err = tx.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM entry_blob WHERE sha256=?1)+(SELECT count(*) FROM entry_revision_blob WHERE sha256=?1)`, hash).Scan(&n)
	return n, err
}

// DeleteBlobIfUnreferenced serializes the reference check with all writes.
func (s *Store) DeleteBlobIfUnreferenced(ctx context.Context, hash string) error {
	p, err := s.blobPath(hash)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	count, err := blobUses(ctx, tx, hash)
	if err != nil {
		return err
	}
	if count != 0 {
		return nil
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM blob WHERE sha256=?`, hash); err != nil {
		return err
	}
	if err = os.Remove(p); err != nil && !os.IsNotExist(err) {
		return err
	}
	return tx.Commit()
}
