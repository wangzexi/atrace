package core

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"
)

// The control points of docs/core.md: what the behaviour fixtures cannot see from outside.

const post = `{"type":"post","source":"weibo","id":"1","author":"u1","text":"a","title":null,"url":null,"files":[],"ts":null,"raw":{"n":1}}`

func open(t *testing.T, dir string) *Core {
	t.Helper()
	c, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func put(t *testing.T, c *Core, body, want string) {
	t.Helper()
	got, no, err := c.put([]byte(body), "")
	if err != nil || no != nil || got != want {
		t.Fatal(got, no, err)
	}
}

func TestVersionsOnlyGrow(t *testing.T) {
	c := open(t, t.TempDir())
	put(t, c, post, "new")
	for _, q := range []string{`UPDATE version SET body='{}'`, `DELETE FROM version`, `UPDATE record SET type='like'`, `DELETE FROM record`} {
		if _, err := c.db.Exec(q); err == nil {
			t.Fatal("allowed: " + q)
		}
	}
}

func TestSourceAndIDAreUnique(t *testing.T) {
	c := open(t, t.TempDir())
	put(t, c, post, "new")
	if _, err := c.db.Exec(`INSERT INTO record(source,id,type) VALUES('weibo','1','post')`); err == nil {
		t.Fatal("a second record with the same identity")
	}
}

func rawLines(t *testing.T, dir string) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "raw.jsonl"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
}

func withRaw(raw string) string { return strings.Replace(post, `{"n":1}`, raw, 1) }

func TestRawIsWrittenWhenItChanges(t *testing.T) {
	dir := t.TempDir()
	c := open(t, dir)
	put(t, c, post, "new")
	put(t, c, post, "duplicate")
	put(t, c, withRaw(`{"n":2,"text":"a\nb"}`), "duplicate")
	put(t, c, withRaw(`null`), "duplicate")
	c.Close()
	c = open(t, dir) // what is already there is remembered
	put(t, c, withRaw(`{"n":2,"text":"a\nb"}`), "duplicate")
	lines := rawLines(t, dir)
	if len(lines) != 2 || !strings.HasPrefix(lines[0], `{"source":"weibo","id":"1","received_at":`) || !strings.HasSuffix(lines[1], `"data":{"n":2,"text":"a\nb"}}`) {
		t.Fatal(lines)
	}
}

func TestRawCutShortByACrashIsDropped(t *testing.T) {
	dir := t.TempDir()
	c := open(t, dir)
	put(t, c, post, "new")
	c.Close()
	f, err := os.OpenFile(filepath.Join(dir, "raw.jsonl"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`{"source":"wei`); err != nil {
		t.Fatal(err)
	}
	f.Close()
	c = open(t, dir)
	put(t, c, withRaw(`{"n":2}`), "duplicate")
	lines := rawLines(t, dir)
	if len(lines) != 2 || !json.Valid([]byte(lines[0])) || !json.Valid([]byte(lines[1])) {
		t.Fatal(lines)
	}
}

func TestFullRawIsSealed(t *testing.T) {
	dir := t.TempDir()
	c := open(t, dir)
	c.raw.limit = 1 // every line fills the file
	put(t, c, post, "new")
	put(t, c, withRaw(`{"n":2}`), "duplicate")
	c.raw.sealing.Wait()
	for i, want := range []string{`{"n":1}`, `{"n":2}`} {
		f, err := os.Open(filepath.Join(dir, fmt.Sprintf("raw-%04d.jsonl.zst", i+1)))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		z, err := zstd.NewReader(f)
		if err != nil {
			t.Fatal(err)
		}
		defer z.Close()
		got, err := io.ReadAll(z)
		if err != nil || !strings.Contains(string(got), `"data":`+want) {
			t.Fatal(string(got), err)
		}
	}
	left, err := filepath.Glob(filepath.Join(dir, "raw*.jsonl*"))
	if err != nil || len(left) != 2 {
		t.Fatal(left, err)
	}
}

func TestEverythingElseSurvivesWithoutRaw(t *testing.T) {
	dir := t.TempDir()
	c := open(t, dir)
	put(t, c, post, "new")
	if err := os.Remove(filepath.Join(dir, "raw.jsonl")); err != nil {
		t.Fatal(err)
	}
	put(t, c, withRaw(`{"n":2}`), "duplicate")
	c.Close()
	if err := os.Remove(filepath.Join(dir, "raw.jsonl")); err != nil {
		t.Fatal(err)
	}
	c = open(t, dir)
	put(t, c, post, "duplicate")
	versions, err := c.history("weibo", "1")
	if err != nil || len(versions) != 1 {
		t.Fatal(len(versions), err)
	}
}

func TestFilesAreNeverRewritten(t *testing.T) {
	c := open(t, t.TempDir())
	sum := sha256.Sum256([]byte("a"))
	hash := hex.EncodeToString(sum[:])
	if err := c.putFile(hash, "image/png", strings.NewReader("a")); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(c.path(hash))
	if err != nil {
		t.Fatal(err)
	}
	if err := c.putFile(hash, "image/jpeg", strings.NewReader("a")); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(c.path(hash))
	if err != nil || !os.SameFile(before, after) {
		t.Fatal("the content was replaced", err)
	}
	left, err := filepath.Glob(filepath.Join(c.files, ".upload-*"))
	if err != nil || len(left) != 0 {
		t.Fatal("temporary files left", left, err)
	}
}

func TestCoreHoldsOnlyFacts(t *testing.T) {
	c := open(t, t.TempDir())
	rows, err := c.db.Query(`SELECT name FROM sqlite_master WHERE type='table' ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		names = append(names, n)
	}
	if got := strings.Join(names, " "); got != "file record version" {
		t.Fatal("tables: " + got)
	}
}
