// Package store provides the private archive's SQLite and blob storage.
package store

import (
	"context"
	"database/sql"
	_ "embed"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"

	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schema string

// Store owns a single writer and a separate pool of readers. All mutations of
// the database and blob directory must hold mu for their entire duration.
type Store struct {
	Refresh  RefreshHub
	revision atomic.Uint64
	writer   *sql.DB
	reader   *sql.DB
	blobsDir string
	mu       sync.Mutex
}

// Open opens or creates an archive. dbPath and blobsDir must name private storage.
func Open(dbPath, blobsDir string) (*Store, error) {
	if dbPath == "" || blobsDir == "" {
		return nil, fmt.Errorf("database and blob paths are required")
	}
	abs, err := filepath.Abs(dbPath)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0700); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(blobsDir, 0700); err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: abs}
	q := u.Query()
	for _, p := range []string{"foreign_keys(1)", "journal_mode(WAL)", "busy_timeout(5000)", "secure_delete(1)"} {
		q.Add("_pragma", p)
	}
	q.Set("_txlock", "immediate")
	u.RawQuery = q.Encode()
	w, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	w.SetMaxOpenConns(1)
	if err := upgradeSessionKind(w); err != nil {
		w.Close()
		return nil, fmt.Errorf("upgrade session kind: %w", err)
	}
	if _, err = w.Exec(schema); err != nil {
		w.Close()
		return nil, fmt.Errorf("initialize schema: %w", err)
	}
	r, err := sql.Open("sqlite", u.String())
	if err != nil {
		w.Close()
		return nil, err
	}
	if err = r.Ping(); err != nil {
		r.Close()
		w.Close()
		return nil, err
	}
	return &Store{writer: w, reader: r, blobsDir: blobsDir}, nil
}

func (s *Store) Close() error {
	e := s.reader.Close()
	if err := s.writer.Close(); e == nil {
		e = err
	}
	return e
}

// withWrite runs a transaction using the single immediate writer connection.
func (s *Store) withWrite(ctx context.Context, f func(*sql.Tx) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = f(tx); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	s.revision.Add(1)
	return nil
}

// Revision advances after writes committed by this store.
func (s *Store) Revision() uint64 { return s.revision.Load() }
