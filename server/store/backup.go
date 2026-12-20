package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
)

// Backup creates a consistent snapshot and verifies every referenced blob.
// The destination must be empty; archive writes are blocked during the copy.
func (s *Store) Backup(ctx context.Context, destDir string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(destDir, 0700); err != nil {
		return err
	}
	names, err := os.ReadDir(destDir)
	if err != nil {
		return err
	}
	if len(names) != 0 {
		return fmt.Errorf("backup destination must be empty")
	}
	dbPath, err := filepath.Abs(filepath.Join(destDir, "archive.sqlite"))
	if err != nil {
		return err
	}
	if _, err = s.writer.ExecContext(ctx, `VACUUM INTO ?`, dbPath); err != nil {
		return err
	}
	u := url.URL{Scheme: "file", Path: dbPath}
	q := u.Query()
	q.Set("mode", "ro")
	q.Add("_pragma", "query_only(1)")
	u.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, `SELECT sha256,size_bytes FROM blob WHERE sha256 IN (SELECT sha256 FROM entry_blob UNION SELECT sha256 FROM entry_revision_blob)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var hash string
		var size int64
		if err = rows.Scan(&hash, &size); err != nil {
			return err
		}
		src, err := s.blobPath(hash)
		if err != nil {
			return err
		}
		in, err := os.Open(src)
		if err != nil {
			return err
		}
		dest := filepath.Join(destDir, "blobs", hash[:2], hash[2:4], hash)
		if err = os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
			in.Close()
			return err
		}
		out, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			in.Close()
			return err
		}
		h := sha256.New()
		n, copyErr := io.Copy(io.MultiWriter(out, h), in)
		in.Close()
		closeErr := out.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
		if n != size || hex.EncodeToString(h.Sum(nil)) != hash {
			return fmt.Errorf("blob %s failed verification", hash)
		}
	}
	return rows.Err()
}
