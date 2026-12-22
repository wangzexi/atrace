// Package auth keeps the access tokens: the server hands each request's token to the core and the view
// layer as a scope, and nothing else about a token is known outside this package.
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

const schema = `CREATE TABLE IF NOT EXISTS access_token (
  id INTEGER PRIMARY KEY,
  token_hash BLOB NOT NULL UNIQUE,
  scope TEXT NOT NULL,
  created_at BIGINT NOT NULL,
  revoked_at BIGINT
)`

// Tokens is the table of access tokens. Only the digest of a token is stored.
type Tokens struct{ db *sql.DB }

// Open opens or creates the token database.
func Open(path string) (*Tokens, error) {
	if path == "" {
		return nil, fmt.Errorf("a database path is required")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o700); err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: abs}
	q := u.Query()
	for _, p := range []string{"journal_mode(WAL)", "busy_timeout(5000)"} {
		q.Add("_pragma", p)
	}
	u.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err = db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("initialize schema: %w", err)
	}
	return &Tokens{db}, nil
}

func (t *Tokens) Close() error { return t.db.Close() }

func validScope(s string) bool {
	if s == "admin" || s == "write:*" {
		return true
	}
	return strings.HasPrefix(s, "write:") && len(s) > len("write:")
}

// Create returns a new token; it is shown only once.
func (t *Tokens) Create(scope string) (string, error) {
	if !validScope(scope) {
		return "", fmt.Errorf("invalid scope %q: use admin, write:* or write:<source>", scope)
	}
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	raw := base64.RawURLEncoding.EncodeToString(b[:])
	h := sha256.Sum256([]byte(raw))
	if _, err := t.db.Exec(`INSERT INTO access_token(token_hash,scope,created_at) VALUES(?,?,?)`, h[:], scope, time.Now().UnixMilli()); err != nil {
		return "", err
	}
	return raw, nil
}

// Scope gives the scope of a token, or an error for one that is unknown or revoked.
func (t *Tokens) Scope(raw string) (string, error) {
	h := sha256.Sum256([]byte(raw))
	var scope string
	err := t.db.QueryRow(`SELECT scope FROM access_token WHERE token_hash=? AND revoked_at IS NULL`, h[:]).Scan(&scope)
	return scope, err
}
