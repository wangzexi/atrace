package api

import (
	"context"
	"github.com/wangzexi/atrace/server/v2/store"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSourceGoldenPutIsIdempotent(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "a.db"), filepath.Join(t.TempDir(), "blobs"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	h := NewHandler(s, "")
	token, err := s.CreateToken("admin")
	if err != nil {
		t.Fatal(err)
	}
	post := func(source string) {
		f, e := os.Open(filepath.Join("..", "..", "..", "client", "sources", source, "testdata", "golden.ndjson"))
		if e != nil {
			t.Fatal(e)
		}
		defer f.Close()
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/v1/put", f)
		r.Header.Set("Content-Type", "application/x-ndjson")
		r.Header.Set("Authorization", "Bearer "+token)
		h.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			b, _ := io.ReadAll(w.Result().Body)
			t.Fatalf("put %d %s", w.Code, b)
		}
	}
	post("codex")
	before, err := s.BrowserStats(context.Background(), "admin")
	if err != nil {
		t.Fatal(err)
	}
	post("codex")
	after, err := s.BrowserStats(context.Background(), "admin")
	if err != nil || before.Entries != after.Entries || before.Sources["codex-mini-eu"] != after.Sources["codex-mini-eu"] {
		t.Fatalf("second put changed counts: before=%+v after=%+v", before, after)
	}
	cs, err := s.ListContainers(context.Background(), "admin", "ai", 10)
	if err != nil || len(cs) != 1 {
		t.Fatalf("containers: %v %v", cs, err)
	}
	if cs[0].Title != "List the files" {
		t.Fatalf("title %q", cs[0].Title)
	}
	items, err := s.BrowserContainers(context.Background(), "admin")
	if err != nil || len(items) != 1 {
		t.Fatalf("browser containers: %v %v", items, err)
	}
	if items[0].MessageCount != 3 || !strings.Contains(items[0].Meta, `"platform":"Codex"`) || !strings.Contains(items[0].Meta, `"environment"`) {
		t.Fatalf("meta/count: %d %s", items[0].MessageCount, items[0].Meta)
	}
	entries, err := s.ReadContainerEntries(context.Background(), "admin", cs[0].ID, true)
	if err != nil || len(entries) != 3 {
		t.Fatalf("entries: %v %v", entries, err)
	}
	if strings.Contains(entries[0].Text, "environment_context") {
		t.Fatal("envelope entered as an entry")
	}
	post("pi")
	cs, err = s.ListContainers(context.Background(), "admin", "ai", 10)
	if err != nil || len(cs) != 2 {
		t.Fatalf("both source containers: %v %v", cs, err)
	}
	piID := cs[0].ID
	if cs[0].Source != "pi-mini-eu" {
		piID = cs[1].ID
	}
	piEntries, err := s.ReadContainerEntries(context.Background(), "admin", piID, true)
	if err != nil || len(piEntries) != 2 {
		t.Fatalf("pi entries: %v %v", piEntries, err)
	}
}
