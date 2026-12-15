package api

import (
	"bufio"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wangzexi/atrace/server/v2/store"
)

func TestRefresh(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(filepath.Join(dir, "db"), filepath.Join(dir, "blobs"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	owner, _ := s.CreateToken("admin")
	writer, _ := s.CreateToken("write:notes")
	other, _ := s.CreateToken("write:other")
	post := store.PutRecord{Type: "entry", Source: "notes", NativeID: "post", Kind: "post", ContainerNativeID: "feed", ActorNativeID: "alex", Text: "archive", TS: 1}
	if err = s.PutBatch(t.Context(), "admin", []store.PutRecord{
		{Type: "container", Source: "notes", NativeID: "session", Kind: "ai", Title: "Chat"},
		{Type: "container", Source: "notes", NativeID: "feed", Kind: "feed"}, post,
	}); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("/v1/", NewHandler(s, ""))
	RegisterWebUI(mux, s, dir, "", false, SiteConfig{})
	server := httptest.NewServer(mux)
	defer server.Close()
	request := func(method, path, token, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	const stream = "/v1/refresh/stream?source=notes"
	const conversation = "/api/conversations/1"
	if w := request("GET", conversation+"?wait=5", owner, ""); w.Code != 200 || !strings.Contains(w.Body.String(), "Chat") {
		t.Fatal(w.Code, w.Body)
	}
	if w := request("GET", stream, other, ""); w.Code != 403 {
		t.Fatal(w.Code)
	}
	r, _ := http.NewRequest("GET", server.URL+stream, nil)
	r.Header.Set("Authorization", "Bearer "+writer)
	resp, err := (&http.Client{Timeout: 3 * time.Second}).Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	scan := bufio.NewScanner(resp.Body)
	event := func(target string) string {
		t.Helper()
		var ev store.RefreshEvent
		for scan.Scan() {
			if scan.Text() == "event: refresh" && scan.Scan() && json.Unmarshal([]byte(strings.TrimPrefix(scan.Text(), "data: ")), &ev) == nil && ev.ID != "" && len(ev.Targets) == 1 && ev.Targets[0] == target {
				return ev.ID
			}
			if strings.HasPrefix(scan.Text(), "data:") {
				t.Fatal(scan.Text())
			}
		}
		t.Fatalf("missing refresh %s: %v", target, scan.Err())
		return ""
	}
	answer := func(id, token, status string, code int) {
		t.Helper()
		w := request("POST", "/v1/refresh/"+id, token, `{"status":"`+status+`"}`)
		if w.Code != code {
			t.Fatal(w.Code, w.Body)
		}
	}
	answer("unknown", writer, "updated", 404)
	for _, path := range []string{"/api/conversations", "/index.md", "/v1/search?q=archive", conversation, conversation} {
		if w := request("GET", path, owner, ""); w.Code != 200 {
			t.Fatal(path, w.Code, w.Body)
		}
	}
	id := event("session")
	answer(id, other, "updated", 403)
	answer(id, writer, "invalid", 400)
	answer(id, writer, "queued", 204)
	if w := request("GET", conversation+"?wait=5", owner, ""); w.Code != 200 {
		t.Fatal(w.Code)
	}
	answer(id, writer, "updated", 204)
	answer(id, writer, "updated", 404)
	result := make(chan *httptest.ResponseRecorder, 1)
	go func() { result <- request("GET", "/api/entry?ref=e01&wait=5", owner, "") }()
	id = event("post")
	post.Text = "fresh"
	post.ObservedAt = 2
	raw, _ := json.Marshal(post)
	if w := request("POST", "/v1/put", writer, string(raw)); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	answer(id, writer, "updated", 204)
	if w := <-result; w.Code != 200 || !strings.Contains(w.Body.String(), "fresh") {
		t.Fatal(w.Code, w.Body)
	}
}
