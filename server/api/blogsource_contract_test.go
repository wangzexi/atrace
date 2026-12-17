package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/wangzexi/atrace/server/store"
)

func TestBlogGoldenPut(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(filepath.Join(dir, "archive.db"), filepath.Join(dir, "blobs"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	core := NewHandler(s)
	token, err := s.CreateToken("write:blog")
	if err != nil {
		t.Fatal(err)
	}
	web := http.NewServeMux()
	RegisterWebUI(web, s, dir, true, SiteConfig{})
	fixture := func(name string) []byte {
		t.Helper()
		b, err := os.ReadFile(filepath.Join("..", "..", "client", "sources", "blog", "testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	request := func(h http.Handler, method, path string, body []byte, want int) []byte {
		t.Helper()
		r := httptest.NewRequest(method, path, bytes.NewReader(body))
		if method != "GET" {
			r.Header.Set("Authorization", "Bearer "+token)
			if method == "POST" {
				r.Header.Set("Content-Type", "application/x-ndjson")
			}
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body.String())
		}
		return w.Body.Bytes()
	}
	// The archive holds the image bytes the golden refers to; a data source uploads them before the put.
	image := []byte{137, 80, 78, 71}
	request(core, "PUT", fmt.Sprintf("/v1/blobs/%x", sha256.Sum256(image)), image, 201)
	golden := fixture("golden.ndjson")
	ingest := func() []store.Entry {
		t.Helper()
		request(core, "POST", "/v1/put", golden, 200)
		stats, err := s.BrowserStats(t.Context(), "admin")
		if err != nil || stats.Entries != 2 || stats.Sources["blog"] != 2 || stats.Blobs != 1 {
			t.Fatalf("stats %+v: %v", stats, err)
		}
		feeds, err := s.ListContainers(t.Context(), "admin", "feed", 10)
		if err != nil || len(feeds) != 1 || feeds[0].Source != "blog" || feeds[0].NativeID != "public" {
			t.Fatalf("feeds %+v: %v", feeds, err)
		}
		rows, err := s.ReadContainerEntries(t.Context(), "admin", feeds[0].ID, true)
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	before := ingest()
	const account = "blog:alex"
	person, err := s.WebSavePerson(t.Context(), 0, "alex", []string{account})
	if err != nil {
		t.Fatal(err)
	}
	if after := ingest(); !reflect.DeepEqual(before, after) {
		t.Fatalf("replay changed entries: %+v -> %+v", before, after)
	}
	if got, err := s.WebPersonOf(t.Context(), account); err != nil || got != person {
		t.Fatalf("replay changed person link from %d to %d: %v", person, got, err)
	}
	counts := map[string]int{}
	for _, e := range before {
		counts[e.Kind]++
	}
	if !maps.Equal(counts, map[string]int{"post": 2}) {
		t.Fatal(counts)
	}
	var page struct {
		Entries []webEntry `json:"entries"`
	}
	body := request(web, "GET", "/api/entries", nil, 200)
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatal(err)
	}
	for _, e := range page.Entries {
		if e.ID == "blog:abc123" && e.Post != nil && e.Post.Title == "First post" && len(e.Post.Images) == 1 && len(e.Post.Attachments) == 1 {
			return
		}
	}
	t.Fatalf("missing the first article in %s", body)
}
