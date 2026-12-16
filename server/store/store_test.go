package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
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

func TestWebDaySummaryBoundary(t *testing.T) {
	d := t.TempDir()
	s, err := Open(filepath.Join(d, "db"), filepath.Join(d, "blobs"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	records := []PutRecord{{Type: "container", Source: "example", NativeID: "chat", Kind: "ai"}}
	for _, x := range []struct{ id, kind, text, ts string }{
		{"before", "message", "before", "2026-12-14T15:59:59Z"}, {"first", "message", "first", "2026-12-14T16:00:00Z"}, {"last", "message", "latest", "2026-12-15T15:59:00Z"}, {"event", "event", "event", "2026-12-15T15:59:30Z"}, {"empty", "message", " ", "2026-12-15T15:59:40Z"}, {"after", "message", "after", "2026-12-15T16:00:00Z"},
	} {
		at, e := time.Parse(time.RFC3339, x.ts)
		if e != nil {
			t.Fatal(e)
		}
		records = append(records, PutRecord{Type: "entry", Source: "example", NativeID: x.id, ContainerNativeID: "chat", ActorNativeID: "alex", Kind: x.kind, Text: x.text, TS: at.UnixMilli()})
	}
	if err := s.PutBatch(ctx, "admin", records); err != nil {
		t.Fatal(err)
	}
	count, text, at, err := s.WebDaySummary(ctx, 1, "2026-12-15")
	expected, _ := time.Parse(time.RFC3339, "2026-12-15T15:59:00Z")
	if err != nil || count != 2 || text != "latest" || at != expected.UnixMilli() {
		t.Fatalf("count=%d text=%q at=%d err=%v", count, text, at, err)
	}
}

func TestWebChatNamesUsesWhatTheSourceReported(t *testing.T) {
	d := t.TempDir()
	s, err := Open(filepath.Join(d, "db"), filepath.Join(d, "blobs"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	records := []PutRecord{
		{Type: "container", Source: "example", NativeID: "chat", Kind: "ai"},
		{Type: "container", Source: "example", NativeID: "quiet", Kind: "ai"},
		{Type: "account", Source: "example", NativeID: "me", Name: "Me", IsSelf: true},
		{Type: "account", Source: "example", NativeID: "bot", Name: "Helper"},
		{Type: "entry", Source: "example", NativeID: "a", ContainerNativeID: "chat", ActorNativeID: "me", Kind: "message", Text: "hi", TS: 1},
		{Type: "entry", Source: "example", NativeID: "b", ContainerNativeID: "chat", ActorNativeID: "bot", Kind: "message", Text: "hello", TS: 2},
		{Type: "entry", Source: "example", NativeID: "c", ContainerNativeID: "quiet", ActorNativeID: "bot", Kind: "message", Text: "alone", TS: 3},
	}
	if err := s.PutBatch(ctx, "admin", records); err != nil {
		t.Fatal(err)
	}
	// The reported name stands, even a plain "Me": nothing is guessed from other accounts.
	if self, peer, err := s.WebChatNames(ctx, 1); err != nil || self != "Me" || peer != "Helper" {
		t.Fatalf("%q %q %v", self, peer, err)
	}
	// With no self side in the conversation only the plain default is left.
	if self, peer, err := s.WebChatNames(ctx, 2); err != nil || self != "我" || peer != "Helper" {
		t.Fatalf("%q %q %v", self, peer, err)
	}
}

func TestWebSourcesCountsEntriesAndSkipsDeleted(t *testing.T) {
	d := t.TempDir()
	s, err := Open(filepath.Join(d, "db"), filepath.Join(d, "blobs"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	records := []PutRecord{
		{Type: "container", Source: "a", NativeID: "c", Kind: "feed"},
		{Type: "container", Source: "b", NativeID: "c", Kind: "feed"},
		{Type: "account", Source: "a", NativeID: "me", Name: "Me", IsSelf: true},
		{Type: "account", Source: "b", NativeID: "me", Name: "Me", IsSelf: true},
		{Type: "entry", Source: "a", NativeID: "1", ContainerNativeID: "c", ActorNativeID: "me", Kind: "post", Text: "one", TS: 1, ObservedAt: 100},
		{Type: "entry", Source: "a", NativeID: "2", ContainerNativeID: "c", ActorNativeID: "me", Kind: "post", Text: "two", TS: 2, ObservedAt: 200},
		{Type: "entry", Source: "b", NativeID: "1", ContainerNativeID: "c", ActorNativeID: "me", Kind: "post", Text: "three", TS: 3, ObservedAt: 300},
	}
	if err := s.PutBatch(ctx, "admin", records); err != nil {
		t.Fatal(err)
	}
	got, err := s.WebSources(ctx)
	want := []WebSource{{Name: "b", Entries: 1, LastObserved: 300}, {Name: "a", Entries: 2, LastObserved: 200}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestAnUnknownTimeNeverErasesAKnownOne(t *testing.T) {
	ctx := context.Background()
	d := t.TempDir()
	s, err := Open(filepath.Join(d, "db"), filepath.Join(d, "blobs"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	base := []PutRecord{
		{Type: "container", Source: "x", NativeID: "public", Kind: "feed"},
		{Type: "account", Source: "x", NativeID: "me", Name: "Me", IsSelf: true},
	}
	like := PutRecord{Type: "entry", Source: "x", NativeID: "like:me:1", ContainerNativeID: "public", ActorNativeID: "me", Kind: "like", RefNativeID: "1", TS: 1700000000000, ObservedAt: 1}
	if err = s.PutBatch(ctx, "admin", append(base, like)); err != nil {
		t.Fatal(err)
	}
	// a source that does not know when the like happened writes it again
	like.TS, like.ObservedAt = 0, 2
	if err = s.PutBatch(ctx, "admin", []PutRecord{like}); err != nil {
		t.Fatal(err)
	}
	id, err := s.EntryID(ctx, "x", "like:me:1")
	if err != nil {
		t.Fatal(err)
	}
	var ts int64
	if err = s.reader.QueryRowContext(ctx, `SELECT ts FROM entry WHERE id=?`, id).Scan(&ts); err != nil || ts != 1700000000000 {
		t.Fatalf("the known time was erased: %d %v", ts, err)
	}
}
