// Package core is the fact store: every distinct snapshot a source submits is kept, and the last one
// received is what reads. docs/core.md says what it does; server/behavior pins it from outside.
package core

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schema string

// Core is one directory: core.sqlite, files/ and the raw archive.
type Core struct {
	// OnChange is called after every submission that stored a new version: the record's source, id and type.
	OnChange func(source, id, kind string)
	dir      string
	db       *sql.DB
	raw      *rawArchive
	files    string
	write    sync.Mutex // one write at a time, so that "differs from the latest" holds
}

func openDB(path, schema string) (*sql.DB, error) {
	q := url.Values{"_pragma": {"journal_mode(WAL)", "busy_timeout(5000)", "foreign_keys(1)"}, "_txlock": {"immediate"}}
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: path, RawQuery: q.Encode()}).String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	if _, err = db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("open %s: %w", filepath.Base(path), err)
	}
	return db, nil
}

// Open opens or creates the core in dir.
func Open(dir string) (*Core, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	c := &Core{dir: dir, files: filepath.Join(dir, "files")}
	if err := os.MkdirAll(c.files, 0700); err != nil {
		return nil, err
	}
	if c.db, err = openDB(filepath.Join(dir, "core.sqlite"), schema); err != nil {
		return nil, err
	}
	if c.raw, err = openRaw(dir); err != nil {
		c.db.Close()
		return nil, err
	}
	return c, nil
}

// Database is the file of the facts; a view opens it read-only.
func (c *Core) Database() string { return filepath.Join(c.dir, "core.sqlite") }

// FilePath is where the content of an uploaded file is; its type is in the database.
func (c *Core) FilePath(hash string) string { return c.path(hash) }

// Close waits for sealing to finish and closes the database.
func (c *Core) Close() error {
	c.raw.sealing.Wait()
	return c.db.Close()
}

type version struct {
	body       []byte
	receivedAt int64
}

func (c *Core) recordedType(source, id string) (string, error) {
	var kind string
	err := c.db.QueryRow(`SELECT type FROM record WHERE source=? AND id=?`, source, id).Scan(&kind)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return kind, err
}

// latest is the one place that says which version of a record is current.
func (c *Core) latest(source, id string) (*version, error) {
	v := &version{}
	err := c.db.QueryRow(`SELECT v.body, v.received_at FROM record r JOIN version v ON v.record=r.n
		WHERE r.source=? AND r.id=? ORDER BY v.n DESC LIMIT 1`, source, id).Scan(&v.body, &v.receivedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return v, err
}

func (c *Core) history(source, id string) ([]version, error) {
	rows, err := c.db.Query(`SELECT v.body, v.received_at FROM record r JOIN version v ON v.record=r.n
		WHERE r.source=? AND r.id=? ORDER BY v.n`, source, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var versions []version
	for rows.Next() {
		var v version
		if err := rows.Scan(&v.body, &v.receivedAt); err != nil {
			return nil, err
		}
		versions = append(versions, v)
	}
	return versions, rows.Err()
}

// put checks and stores one submission and says "new", "changed" or "duplicate".
func (c *Core) put(body []byte, allowed string) (string, *refusal, error) {
	c.write.Lock()
	defer c.write.Unlock()
	r, no, err := check(body, allowed, c.hasFile, c.recordedType)
	if no != nil || err != nil {
		return "", no, err
	}
	old, err := c.latest(r.source, r.id)
	if err != nil {
		return "", nil, err
	}
	now := time.Now().UnixMilli()
	result := "duplicate"
	if old == nil || !bytes.Equal(old.body, r.body) {
		result = "changed"
		tx, err := c.db.Begin()
		if err != nil {
			return "", nil, err
		}
		defer tx.Rollback()
		if old == nil {
			result = "new"
			if _, err := tx.Exec(`INSERT INTO record(source,id,type) VALUES(?,?,?)`, r.source, r.id, r.kind); err != nil {
				return "", nil, err
			}
		}
		if _, err := tx.Exec(`INSERT INTO version(record,body,received_at) SELECT n,?,? FROM record WHERE source=? AND id=?`, string(r.body), now, r.source, r.id); err != nil {
			return "", nil, err
		}
		if err := tx.Commit(); err != nil {
			return "", nil, err
		}
	}
	// If this fails the caller sends again: the version is then a duplicate and raw is retried.
	if r.raw != nil {
		err = c.raw.add(r.source, r.id, r.raw, now)
	}
	return result, nil, err
}

func (c *Core) path(hash string) string {
	return filepath.Join(c.files, hash[:2], hash[2:4], hash)
}

// fileType is the type of an uploaded file, "" if there is none.
func (c *Core) fileType(hash string) (string, error) {
	var mime string
	err := c.db.QueryRow(`SELECT mime FROM file WHERE sha256=?`, hash).Scan(&mime)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return mime, err
}

func (c *Core) hasFile(hash string) (bool, error) {
	mime, err := c.fileType(hash)
	return mime != "", err
}

type mismatch struct{ got string }

func (m mismatch) Error() string { return "content hashes to " + m.got }

// putFile stores content under its hash. Content already there is never rewritten; the type is the one
// given last.
func (c *Core) putFile(hash, mime string, content io.Reader) error {
	tmp, err := os.CreateTemp(c.files, ".upload-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(tmp, h), content); err != nil {
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != hash {
		return mismatch{got}
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	final := c.path(hash)
	if err := os.MkdirAll(filepath.Dir(final), 0700); err != nil {
		return err
	}
	// Link, unlike rename, refuses to replace.
	if err := os.Link(tmp.Name(), final); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	_, err = c.db.Exec(`INSERT INTO file(sha256,mime) VALUES(?,?) ON CONFLICT(sha256) DO UPDATE SET mime=excluded.mime`, hash, mime)
	return err
}
