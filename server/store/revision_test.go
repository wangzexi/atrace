package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"strings"
	"testing"
)

func TestAPutReplacesTheEntryAndKeepsTheOldVersion(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, err := Open(filepath.Join(dir, "archive.sqlite"), filepath.Join(dir, "blobs"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	blob := func(content string) string {
		sum := sha256.Sum256([]byte(content))
		hash := hex.EncodeToString(sum[:])
		if _, err := s.PutBlob(hash, strings.NewReader(content)); err != nil {
			t.Fatal(err)
		}
		return hash
	}
	first, second, added := blob("first"), blob("second"), blob("added")
	observed := int64(0)
	put := func(blobs ...PutBlob) {
		t.Helper()
		observed++
		if err := s.PutBatch(ctx, "admin", []PutRecord{
			{Type: "container", Source: "weibo", NativeID: "public", Kind: "feed"},
			{Type: "entry", Source: "weibo", NativeID: "1", ContainerNativeID: "public", ActorNativeID: "a", Kind: "post", TS: 1, ObservedAt: observed, Text: "list", Blobs: blobs},
		}); err != nil {
			t.Fatal(err)
		}
	}
	image := func(idx int, hash string) PutBlob {
		return PutBlob{Idx: idx, Kind: "image", SHA256: hash, MIME: "image/jpeg"}
	}
	count := func(query string) (n int) {
		t.Helper()
		if err := s.reader.QueryRow(query).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	put(image(0, first), image(1, added))
	put(image(1, added), image(0, first))
	if n := count(`SELECT count(*) FROM entry_revision`); n != 0 {
		t.Fatalf("the same snapshot made %d revisions", n)
	}

	put(image(0, second))
	if n := count(`SELECT count(*) FROM entry_blob`); n != 1 {
		t.Fatalf("an image that left the post is still on it: %d attachments", n)
	}
	if n := count(`SELECT count(*) FROM entry_revision_blob WHERE rev=1 AND (idx=0 AND sha256='` + first + `' OR idx=1 AND sha256='` + added + `')`); n != 2 {
		t.Fatal("the old version is not whole")
	}
	put()
	if n := count(`SELECT count(*) FROM entry_blob`); n != 0 {
		t.Fatalf("%d attachments after all were removed", n)
	}
	if err := s.DeleteBlobIfUnreferenced(ctx, first); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.HasBlob(first); err != nil || !ok {
		t.Fatal("an image of an old version was removed", err)
	}
	backup := filepath.Join(dir, "backup")
	if err := s.Backup(ctx, backup); err != nil {
		t.Fatal(err)
	}
	if matches, _ := filepath.Glob(filepath.Join(backup, "blobs", first[:2], first[2:4], first)); len(matches) != 1 {
		t.Fatal("backup misses the old image")
	}

	id, err := s.EntryID(ctx, "weibo", "1")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteEntry(ctx, id, false); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.HasBlob(first); ok {
		t.Fatal("delete left the old image behind")
	}
	if n := count(`SELECT count(*) FROM entry_revision_blob`); n != 0 {
		t.Fatalf("delete left %d old attachments", n)
	}
}
