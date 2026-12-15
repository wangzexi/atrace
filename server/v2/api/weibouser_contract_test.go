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
	"strconv"
	"testing"

	"github.com/wangzexi/atrace/server/v2/store"
)

func TestWeiboUserGoldenPut(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(filepath.Join(dir, "archive.db"), filepath.Join(dir, "blobs"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	core := NewHandler(s, "")
	token, err := s.CreateToken("write:weibo-user")
	if err != nil {
		t.Fatal(err)
	}
	web := http.NewServeMux()
	RegisterWebUI(web, s, dir, "", true, SiteConfig{})
	fixture := func(name string) []byte {
		t.Helper()
		b, err := os.ReadFile(filepath.Join("..", "..", "..", "client", "sources", "weibo-user", "testdata", name))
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
	image := fixture("image.png")
	hash := fmt.Sprintf("%x", sha256.Sum256(image))
	blob := "/v1/blobs/" + hash
	request(core, "HEAD", blob, nil, 404)
	request(core, "PUT", blob, image, 201)
	request(core, "HEAD", blob, nil, 200)
	golden := fixture("golden.ndjson")
	ingest := func() []store.Entry {
		t.Helper()
		request(core, "POST", "/v1/put", golden, 200)
		stats, err := s.BrowserStats(t.Context(), "admin")
		if err != nil || stats.Entries != 8 || stats.Sources["weibo-user"] != 8 || stats.Blobs != 1 {
			t.Fatalf("stats %+v: %v", stats, err)
		}
		feeds, err := s.ListContainers(t.Context(), "admin", "feed", 10)
		if err != nil || len(feeds) != 1 || feeds[0].Source != "weibo-user" || feeds[0].NativeID != "public" {
			t.Fatalf("feeds %+v: %v", feeds, err)
		}
		rows, err := s.ReadContainerEntries(t.Context(), "admin", feeds[0].ID, true)
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	before := ingest()
	const account = "weibo-user:1000000001"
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
	if !maps.Equal(counts, map[string]int{"post": 4, "comment": 3, "repost": 1}) {
		t.Fatal(counts)
	}
	var page struct {
		Entries []webEntry `json:"entries"`
	}
	body := request(web, "GET", "/api/entries?person="+strconv.FormatInt(person, 10), nil, 200)
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatal(err)
	}
	for _, e := range page.Entries {
		if e.ID != "weibo-user:9304330510355219" {
			continue
		}
		p := e.Post
		if p == nil || p.Content != "示例文本 [微笑]" || len(p.Images) != 1 || p.Images[0] != "/files/"+hash {
			t.Fatalf("unexpected post: %+v", p)
		}
		if !bytes.Equal(request(web, "GET", p.Images[0], nil, 200), image) {
			t.Fatal("image bytes changed")
		}
		return
	}
	t.Fatalf("missing image post in %s", body)
}
