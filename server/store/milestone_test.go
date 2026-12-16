package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMilestoneArchive(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db := filepath.Join(dir, "archive.sqlite")
	s, e := Open(db, filepath.Join(dir, "blobs"))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	put := func(rs ...PutRecord) {
		t.Helper()
		if e := s.PutBatch(ctx, "admin", rs); e != nil {
			t.Fatal(e)
		}
	}
	sum := sha256.Sum256([]byte("blob secret"))
	h := hex.EncodeToString(sum[:])
	if _, e = s.PutBlob(h, strings.NewReader("blob secret")); e != nil {
		t.Fatal(e)
	}
	c := PutRecord{Type: "container", Source: "pi-air", NativeID: "s", Kind: "session", HeadNativeID: "m3"}
	other := PutRecord{Type: "container", Source: "pi-mini-eu", NativeID: "s", Kind: "session"}
	put(c, other)
	entry := func(id, ref, text string, ts int64) PutRecord {
		return PutRecord{Type: "entry", Source: "pi-air", NativeID: id, ContainerNativeID: "s", ActorNativeID: "me", Kind: "message", RefNativeID: ref, TS: ts, ObservedAt: ts, Text: text}
	}
	m1 := entry("m1", "", "王签合同和机票", 1)
	m2 := entry("m2", "m1", "very secret password", 2)
	m2.Blobs = []PutBlob{{Idx: 0, Kind: "audio", SHA256: h, MIME: "audio/wav"}}
	m3 := entry("m3", "m2", "A", 3)
	put(m3, m2, m1)
	m3.Text = "B"
	m3.ObservedAt = 4
	put(m3)
	m3.Text = "A"
	m3.ObservedAt = 5
	put(m3)
	var count int
	if e = s.reader.QueryRow(`SELECT count(*) FROM entry_revision WHERE entry_id=(SELECT id FROM entry WHERE native_id='m3')`).Scan(&count); e != nil || count != 2 {
		t.Fatalf("revisions %d %v", count, e)
	}
	m3.Text = "stale"
	m3.ObservedAt = 1
	put(m3)
	for _, q := range []string{"合同", "机票", "签合同", "王"} {
		v, e := s.Search(ctx, "admin", q, 10)
		if e != nil || len(v) != 1 {
			t.Fatalf("search %s: %v %v", q, v, e)
		}
	}
	v, e := s.Search(ctx, "admin", "签合，合同", 10)
	if e != nil || len(v) != 0 {
		t.Fatalf("boundary %v %v", v, e)
	}
	cs, e := s.ListContainers(ctx, "admin", "session", 10)
	if e != nil {
		t.Fatal(e)
	}
	var cid int64
	for _, v := range cs {
		if v.Source == "pi-air" {
			cid = v.ID
		}
	}
	entries, e := s.ReadContainerEntries(ctx, "admin", cid, false)
	if e != nil || len(entries) != 3 {
		t.Fatalf("branch %v %v", entries, e)
	}
	mid := entries[1].ID
	p, e := s.PublishContainer(ctx, cid, "")
	if e != nil || len(p.Ref) != 8 {
		t.Fatalf("publish %v %v", p, e)
	}
	backup := filepath.Join(dir, "backup")
	if e = s.Backup(ctx, backup); e != nil {
		t.Fatal(e)
	}
	restore, e := Open(filepath.Join(backup, "archive.sqlite"), filepath.Join(backup, "blobs"))
	if e != nil {
		t.Fatal(e)
	}
	found, e := restore.Search(ctx, "admin", "合同", 10)
	if e != nil || len(found) != 1 {
		t.Fatalf("restored search %v %v", found, e)
	}
	if ok, _ := restore.HasBlob(h); !ok {
		t.Fatal("restored blob missing")
	}
	restore.Close()
	if e = s.DeleteEntry(ctx, mid, false); e != nil {
		t.Fatal(e)
	}
	entries, e = s.ReadContainerEntries(ctx, "admin", cid, false)
	if e != nil || len(entries) != 2 || entries[0].NativeID != "m1" || entries[1].NativeID != "m3" {
		t.Fatalf("tombstone chain %v %v", entries, e)
	}
	if ok, _ := s.HasBlob(h); ok {
		t.Fatal("blob survives deletion")
	}
	ps, e := s.ListPublications(ctx)
	if e != nil || len(ps) != 1 {
		t.Fatal(e)
	}
	for _, p := range []string{db, db + "-wal"} {
		b, e := os.ReadFile(p)
		if e != nil && !os.IsNotExist(e) {
			t.Fatal(e)
		}
		if strings.Contains(string(b), "very secret password") {
			t.Fatalf("secret in %s", p)
		}
	}
	missing := entry("bad", "", "", 1)
	missing.ContainerNativeID = "absent"
	missing.Blobs = []PutBlob{{Kind: "file", SHA256: strings.Repeat("a", 64)}}
	e = s.PutBatch(ctx, "admin", []PutRecord{missing})
	var me *MissingError
	if !errors.As(e, &me) || len(me.MissingContainers) != 1 || len(me.MissingBlobs) != 1 {
		t.Fatalf("missing %v", e)
	}
	c2 := c
	c2.NativeID = "different"
	put(c2)
	m3.ContainerNativeID = "different"
	m3.ObservedAt = 9
	e = s.PutBatch(ctx, "admin", []PutRecord{m3})
	var ce *ConflictError
	if !errors.As(e, &ce) {
		t.Fatalf("conflict %v", e)
	}
}

func TestMergeScopeAndReposts(t *testing.T) {
	ctx := context.Background()
	d := t.TempDir()
	s, e := Open(filepath.Join(d, "a.sqlite"), filepath.Join(d, "blobs"))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	sum := sha256.Sum256([]byte("full"))
	h := hex.EncodeToString(sum[:])
	if _, e = s.PutBlob(h, strings.NewReader("full")); e != nil {
		t.Fatal(e)
	}
	recs := []PutRecord{{Type: "container", Source: "wechat", NativeID: "public", Kind: "feed"}, {Type: "container", Source: "pi-air", NativeID: "session", Kind: "session"}, {Type: "container", Source: "pi-mini-eu", NativeID: "session", Kind: "session"}, {Type: "entry", Source: "wechat", NativeID: "repost:a:1", ContainerNativeID: "public", ActorNativeID: "a", Kind: "repost", Text: "", ObservedAt: 1}, {Type: "entry", Source: "wechat", NativeID: "repost:a:2", ContainerNativeID: "public", ActorNativeID: "a", Kind: "repost", Text: "quote", ObservedAt: 1}, {Type: "entry", Source: "pi-air", NativeID: "m", ContainerNativeID: "session", ActorNativeID: "a", Kind: "message", Text: "voice transcript", State: "gone", ObservedAt: 10, Blobs: []PutBlob{{Idx: 0, Kind: "audio", SHA256: h}}}, {Type: "entry", Source: "pi-mini-eu", NativeID: "m", ContainerNativeID: "session", ActorNativeID: "a", Kind: "message", Text: "other", ObservedAt: 1}}
	if e = s.PutBatch(ctx, "write:*", recs); e != nil {
		t.Fatal(e)
	}
	if e = s.PutBatch(ctx, "write:wechat", recs[3:5]); e != nil {
		t.Fatal(e)
	}
	var n int
	if e = s.reader.QueryRow(`SELECT count(*) FROM entry WHERE source='wechat'`).Scan(&n); e != nil || n != 2 {
		t.Fatalf("dedup %d %v", n, e)
	}
	old := recs[5]
	old.Text = "stale"
	old.State = "live"
	old.ObservedAt = 9
	old.Blobs = nil
	if e = s.PutBatch(ctx, "admin", []PutRecord{old}); e != nil {
		t.Fatal(e)
	}
	replay := old
	replay.ObservedAt = 11
	replay.Text = ""
	replay.State = "gone"
	replay.Blobs = []PutBlob{{Idx: 0, Kind: "audio"}}
	if e = s.PutBatch(ctx, "admin", []PutRecord{replay}); e != nil {
		t.Fatal(e)
	}
	var text, state, hash string
	if e = s.reader.QueryRow(`SELECT e.text,e.state,b.sha256 FROM entry e JOIN entry_blob b ON b.entry_id=e.id WHERE e.source='pi-air'`).Scan(&text, &state, &hash); e != nil || text != "voice transcript" || state != "gone" || hash != h {
		t.Fatalf("merge %q %q %q %v", text, state, hash, e)
	}
	found, e := s.Search(ctx, "admin", "transcript", 10)
	if e != nil || len(found) != 1 {
		t.Fatalf("transcript search %v %v", found, e)
	}
	if e = s.DeleteEntry(ctx, found[0].ID, false); e != nil {
		t.Fatal(e)
	}
	if e = s.PutBatch(ctx, "admin", []PutRecord{recs[5]}); e != nil {
		t.Fatalf("tombstone replay %v", e)
	}
	if v, e := s.Search(ctx, "admin", "transcript", 10); e != nil || len(v) != 0 {
		t.Fatalf("resurrection %v %v", v, e)
	}
	if _, e = s.PublishEntry(ctx, found[0].ID, ""); e == nil {
		t.Fatal("published deleted entry")
	}
}

func TestActiveBranchAndAllBranches(t *testing.T) {
	ctx := context.Background()
	d := t.TempDir()
	s, e := Open(filepath.Join(d, "a.sqlite"), filepath.Join(d, "blobs"))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	rs := []PutRecord{{Type: "container", Source: "pi", NativeID: "s", Kind: "session", HeadNativeID: "c"}, {Type: "entry", Source: "pi", NativeID: "a", ContainerNativeID: "s", ActorNativeID: "me", Kind: "message", Text: "a", TS: 1}, {Type: "entry", Source: "pi", NativeID: "b", ContainerNativeID: "s", ActorNativeID: "me", Kind: "message", Text: "b", RefNativeID: "a", TS: 2}, {Type: "entry", Source: "pi", NativeID: "c", ContainerNativeID: "s", ActorNativeID: "me", Kind: "message", Text: "c", RefNativeID: "a", TS: 3}}
	if e = s.PutBatch(ctx, "admin", rs); e != nil {
		t.Fatal(e)
	}
	cs, e := s.ListContainers(ctx, "admin", "session", 10)
	if e != nil || len(cs) != 1 {
		t.Fatal(e)
	}
	a, e := s.ReadContainerEntries(ctx, "admin", cs[0].ID, false)
	if e != nil || len(a) != 2 || a[0].NativeID != "a" || a[1].NativeID != "c" {
		t.Fatalf("active %v %v", a, e)
	}
	a, e = s.ReadContainerEntries(ctx, "admin", cs[0].ID, true)
	if e != nil || len(a) != 3 {
		t.Fatalf("all %v %v", a, e)
	}
	if _, e = s.PublishContainer(ctx, cs[0].ID, ""); e != nil {
		t.Fatal(e)
	}
}

func TestPublishingAnAnswerPublishesWhatItAnswers(t *testing.T) {
	ctx := context.Background()
	d := t.TempDir()
	s, e := Open(filepath.Join(d, "db"), filepath.Join(d, "blobs"))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	rec := func(native, kind, ref string) PutRecord {
		r := PutRecord{Type: "entry", Source: "x", NativeID: native, ContainerNativeID: "public", ActorNativeID: "me", Kind: kind, Text: native, TS: 1, ObservedAt: 1}
		if ref != "" {
			r.RefNativeID = ref
		}
		return r
	}
	if e = s.PutBatch(ctx, "admin", []PutRecord{
		{Type: "container", Source: "x", NativeID: "public", Kind: "feed"},
		{Type: "account", Source: "x", NativeID: "me", Name: "Me", IsSelf: true},
		rec("root", "post", ""), rec("mid", "comment", "root"), rec("leaf", "comment", "mid"), rec("other", "post", ""),
	}); e != nil {
		t.Fatal(e)
	}
	items, e := s.WebTimeline(ctx, 50, 0, WebFilter{Types: "Create,Reply"})
	if e != nil {
		t.Fatal(e)
	}
	ids := map[string]int64{}
	for _, it := range items {
		if it.Entry != nil {
			ids[it.Entry.NativeID] = it.Entry.ID
		}
	}
	if _, e = s.PublishEntry(ctx, ids["leaf"], ""); e != nil {
		t.Fatal(e)
	}
	for native, want := range map[string]bool{"leaf": true, "mid": true, "root": true, "other": false} {
		ref, _, e := s.WebPublication(ctx, "entry", ids[native])
		if e != nil || (ref != "") != want {
			t.Fatalf("%s published=%v want %v (%v)", native, ref != "", want, e)
		}
	}
}
