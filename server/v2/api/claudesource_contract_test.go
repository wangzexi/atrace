package api

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/wangzexi/atrace/server/v2/store"
)

func TestClaudeSourceGoldenPut(t *testing.T) {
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
	post := func() {
		f, e := os.Open(filepath.Join("..", "..", "..", "client", "sources", "claude", "testdata", "golden.ndjson"))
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
	post()
	before, err := s.BrowserStats(context.Background(), "admin")
	if err != nil || before.Sources["claude-laptop"] != 6 {
		t.Fatalf("stats %+v: %v", before, err)
	}
	post()
	if after, err := s.BrowserStats(context.Background(), "admin"); err != nil || after.Entries != before.Entries {
		t.Fatalf("second put changed counts: %+v -> %+v (%v)", before, after, err)
	}
	cs, err := s.ListContainers(context.Background(), "admin", "ai", 10)
	if err != nil || len(cs) != 2 {
		t.Fatalf("containers: %v %v", cs, err)
	}
	titles := map[string]bool{}
	for _, c := range cs {
		titles[c.Title] = true
	}
	if !titles["Fix the login bug"] {
		t.Fatalf("titles %v", titles)
	}
	// The answer reads back through the tool call, not through the dropped tool result.
	rows, err := s.ReadContainerEntries(context.Background(), "admin", cs[0].ID, true)
	if err != nil || len(rows) == 0 {
		t.Fatalf("rows %v %v", rows, err)
	}
}
