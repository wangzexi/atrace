package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestWebMarkdownDispatchUsesAPIAndFallsThrough(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/entries", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("q") != "visible" || r.URL.Query().Get("types") != "Create" {
			t.Errorf("query not preserved: %s", r.URL.RawQuery)
		}
		if c, err := r.Cookie("atrace_v2_session"); err != nil || c.Value != "owner-token" {
			t.Errorf("cookie not preserved: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(webEntriesResponse{Entries: []webEntry{{Ref: "e01", Type: "Create", Actor: "Alice", Published: "2026-12-01T10:00:00Z", Post: &webPost{Content: "visible content"}}}})
	})
	mux.HandleFunc("GET /api/entry", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("ref") != "e01" {
			t.Errorf("ref = %q", r.URL.Query().Get("ref"))
		}
		if c, err := r.Cookie("atrace_v2_session"); err != nil || c.Value != "owner-token" {
			t.Errorf("cookie not preserved: %v", err)
		}
		_ = json.NewEncoder(w).Encode(webEntry{Ref: "e01", Type: "Create", Actor: "Alice", Post: &webPost{Content: "entry content"}, Replies: []webReply{{Author: "Bob", Content: "comment"}}})
	})
	markdown := registerWebMarkdown(mux)
	request := func(path string) (*httptest.ResponseRecorder, bool) {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.AddCookie(&http.Cookie{Name: "atrace_v2_session", Value: "owner-token"})
		w := httptest.NewRecorder()
		return w, markdown(w, r)
	}
	w, handled := request("/index.md?q=visible&types=Create")
	if !handled || w.Code != http.StatusOK || w.Header().Get("Content-Type") != webMarkdownType {
		t.Fatalf("index: handled=%v status=%d type=%q body=%s", handled, w.Code, w.Header().Get("Content-Type"), w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "visible content") || strings.Contains(w.Body.String(), "private") {
		t.Fatalf("unexpected timeline markdown: %s", w.Body.String())
	}
	w, handled = request("/e01.md")
	if !handled || w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "entry content") || !strings.Contains(w.Body.String(), "comment") {
		t.Fatalf("entry: handled=%v status=%d body=%s", handled, w.Code, w.Body.String())
	}
	for _, path := range []string{"/", "/settings", "/assets/app.js", "/foo/bar.md"} {
		w, handled = request(path)
		if handled {
			t.Errorf("%s should fall through", path)
		}
	}
}

func TestWebMarkdownPaginationRetainsFilters(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/entries", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("after") != "e02" || r.URL.Query().Get("q") != "needle" || r.URL.Query().Get("limit") != "1" {
			t.Errorf("query not passed to API: %v", r.URL.Query())
		}
		_ = json.NewEncoder(w).Encode(webEntriesResponse{Entries: []webEntry{{Ref: "e03", Type: "Create"}}, Next: "e03", More: true})
	})
	markdown := registerWebMarkdown(mux)
	r := httptest.NewRequest(http.MethodGet, "/index.md?after=e02&q=needle&limit=1", nil)
	r.Host = "archive.example"
	w := httptest.NewRecorder()
	if !markdown(w, r) {
		t.Fatal("index was not handled")
	}
	if !strings.Contains(w.Body.String(), "http://archive.example/index.md?") {
		t.Fatalf("pagination link missing: %s", w.Body.String())
	}
	_, query, _ := strings.Cut(w.Body.String(), "index.md?")
	query, _, _ = strings.Cut(query, ")")
	values, err := url.ParseQuery(query)
	if err != nil || values.Get("after") != "e03" || values.Get("q") != "needle" || values.Get("limit") != "1" {
		t.Fatalf("pagination filters were not retained: %v (%v)", values, err)
	}
}
