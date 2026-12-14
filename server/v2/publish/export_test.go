package publish

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"github.com/wangzexi/atrace/server/v2/store"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExportIsolationAndRemoval(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, e := store.Open(filepath.Join(dir, "a.sqlite"), filepath.Join(dir, "blobs"))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	data := []byte{0xff, 0xd8, 0xff, 0xe1, 0, 8, 's', 'e', 'c', 'r', 'e', 't', 0xff, 0xd9}
	sum := sha256.Sum256(data)
	h := hex.EncodeToString(sum[:])
	if _, e = s.PutBlob(h, strings.NewReader(string(data))); e != nil {
		t.Fatal(e)
	}
	records := []store.PutRecord{{Type: "container", Source: "pi", NativeID: "ai", Kind: "ai"}, {Type: "container", Source: "pi", NativeID: "feed", Kind: "feed"}, {Type: "entry", Source: "pi", NativeID: "visible", ContainerNativeID: "ai", ActorNativeID: "me", Kind: "message", Text: "public text", Blobs: []store.PutBlob{{Kind: "image", SHA256: h}}}, {Type: "entry", Source: "pi", NativeID: "private", ContainerNativeID: "feed", ActorNativeID: "me", Kind: "post", Text: "private text"}}
	if e = s.PutBatch(ctx, "admin", records); e != nil {
		t.Fatal(e)
	}
	cs, e := s.ListContainers(ctx, "admin", "", 10)
	if e != nil {
		t.Fatal(e)
	}
	var ai, feed int64
	for _, c := range cs {
		if c.Kind == "ai" {
			ai = c.ID
		} else {
			feed = c.ID
		}
	}
	if _, e = s.PublishContainer(ctx, feed, ""); e == nil {
		t.Fatal("published feed")
	}
	p, e := s.PublishContainer(ctx, ai, "alias")
	if e != nil {
		t.Fatal(e)
	}
	out := filepath.Join(dir, "public")
	if e = ExportStatic(ctx, s, out); e != nil {
		t.Fatal(e)
	}
	filepath.Walk(out, func(path string, info os.FileInfo, e error) error {
		if e != nil {
			return e
		}
		if !info.IsDir() {
			b, e := os.ReadFile(path)
			if e != nil {
				return e
			}
			if strings.Contains(string(b), "private text") || strings.Contains(string(b), "secret") {
				t.Errorf("private content in %s", path)
			}
		}
		return nil
	})
	backup := filepath.Join(dir, "backup")
	if e = s.Backup(ctx, backup); e != nil {
		t.Fatal(e)
	}
	restored, e := store.Open(filepath.Join(backup, "archive.sqlite"), filepath.Join(backup, "blobs"))
	if e != nil {
		t.Fatal(e)
	}
	defer restored.Close()
	if e = ExportStatic(ctx, restored, filepath.Join(dir, "restored-public")); e != nil {
		t.Fatal(e)
	}
	if _, e = os.Stat(filepath.Join(dir, "restored-public", "p", p.Ref+".html")); e != nil {
		t.Fatal(e)
	}
	if e = s.Unpublish(ctx, p.Ref); e != nil {
		t.Fatal(e)
	}
	if e = ExportStatic(ctx, s, out); e != nil {
		t.Fatal(e)
	}
	for _, p := range []string{filepath.Join(out, "p", p.Ref+".html"), filepath.Join(out, "media", h), filepath.Join(out, "alias")} {
		if _, e = os.Stat(p); !os.IsNotExist(e) {
			t.Fatalf("still exported: %s", p)
		}
	}
}
