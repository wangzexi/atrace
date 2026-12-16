package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"fmt"
	"strings"
	"time"
)

func validScope(s string) bool {
	if s == "admin" || s == "write:*" || s == "read:feed" {
		return true
	}
	for _, p := range []string{"write:", "read:source:"} {
		if strings.HasPrefix(s, p) && len(s) > len(p) {
			return true
		}
	}
	return false
}

// CreateToken returns the token only once; the archive stores its digest.
func (s *Store) CreateToken(scope string) (string, error) {
	if !validScope(scope) {
		return "", fmt.Errorf("invalid scope")
	}
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	raw := base64.RawURLEncoding.EncodeToString(b[:])
	h := sha256.Sum256([]byte(raw))
	err := s.withWrite(context.Background(), func(tx *sql.Tx) error {
		_, e := tx.Exec(`INSERT INTO access_token(token_hash,scope,created_at) VALUES(?,?,?)`, h[:], scope, time.Now().UnixMilli())
		return e
	})
	if err != nil {
		return "", err
	}
	return raw, nil
}

func (s *Store) AuthToken(raw string) (string, error) {
	h := sha256.Sum256([]byte(raw))
	var scope string
	err := s.reader.QueryRow(`SELECT scope FROM access_token WHERE token_hash=? AND revoked_at IS NULL`, h[:]).Scan(&scope)
	return scope, err
}

func (s *Store) RevokeToken(id int64) error {
	return s.withWrite(context.Background(), func(tx *sql.Tx) error {
		_, e := tx.Exec(`UPDATE access_token SET revoked_at=? WHERE id=? AND revoked_at IS NULL`, time.Now().UnixMilli(), id)
		return e
	})
}

func CanWrite(scope, source string) bool {
	return scope == "admin" || scope == "write:*" || scope == "write:"+source
}
