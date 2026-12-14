package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenBlobAndToken(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(filepath.Join(dir, "a.sqlite"), filepath.Join(dir, "blobs"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, pragma := range []struct {
		name string
		want int
	}{{"foreign_keys", 1}, {"secure_delete", 1}, {"busy_timeout", 5000}} {
		var got int
		if err = s.reader.QueryRow("PRAGMA " + pragma.name).Scan(&got); err != nil || got != pragma.want {
			t.Fatalf("%s = %d, %v", pragma.name, got, err)
		}
	}
	sum := sha256.Sum256([]byte("hello"))
	hash := hex.EncodeToString(sum[:])
	if _, err = s.PutBlob(hash, strings.NewReader("wrong")); err == nil {
		t.Fatal("accepted wrong hash")
	}
	if ok, _ := s.HasBlob(hash); ok {
		t.Fatal("mismatched blob exists")
	}
	if n, err := s.PutBlob(hash, strings.NewReader("hello")); err != nil || n != 5 {
		t.Fatalf("PutBlob: %d %v", n, err)
	}
	raw, err := s.CreateToken("read:feed")
	if err != nil {
		t.Fatal(err)
	}
	scope, err := s.AuthToken(raw)
	if err != nil || scope != "read:feed" {
		t.Fatalf("auth: %s %v", scope, err)
	}
	if err = s.DeleteBlobIfUnreferenced(context.Background(), hash); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.HasBlob(hash); ok {
		t.Fatal("unreferenced blob remains")
	}
	if err = s.Backup(context.Background(), filepath.Join(dir, "backup")); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(dir, "backup", "archive.sqlite")); err != nil {
		t.Fatal(err)
	}
}

func TestSearchScopeAndChineseBoundaries(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(filepath.Join(dir, "a.sqlite"), filepath.Join(dir, "blobs"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	_, err = s.writer.Exec(`INSERT INTO account(id,source,native_id) VALUES(1,'pi','user'); INSERT INTO container(id,source,native_id,kind,created_at,updated_at) VALUES(1,'pi','session','ai',0,0); INSERT INTO entry(id,source,native_id,container_id,kind,actor_id,ts,text,observed_at) VALUES(1,'pi','message',1,'message',1,0,'王签合同和机票',0);`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.writer.Exec(`INSERT INTO entry_fts(rowid,tokens) VALUES(1,?)`, strings.Join(tokenize("王签合同和机票"), " "))
	if err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{"合同", "机票", "签合同", "王"} {
		got, err := s.Search(context.Background(), "admin", query, 10)
		if err != nil || len(got) != 1 {
			t.Errorf("search %q: %v %v", query, got, err)
		}
	}
	for _, q := range []struct{ scope, query string }{{"admin", "签合，合同"}, {"read:feed", "合同"}} {
		got, err := s.Search(context.Background(), q.scope, q.query, 10)
		if err != nil || len(got) != 0 {
			t.Errorf("search %#v: %v %v", q, got, err)
		}
	}
}
