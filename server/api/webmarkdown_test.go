package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wangzexi/atrace/server/store"
)

func TestWebMarkdownDispatchUsesAPIAndFallsThrough(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/entries", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("q") != "visible" || r.URL.Query().Get("types") != "Create" {
			t.Errorf("query not preserved: %s", r.URL.RawQuery)
		}
		if c, err := r.Cookie("atrace_session"); err != nil || c.Value != "owner-token" {
			t.Errorf("cookie not preserved: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(webEntriesResponse{Entries: []webEntry{{Ref: "e01", Type: "Create", Actor: "Alice", Published: "2026-12-01T10:00:00Z", Post: &webPost{Content: "visible content"}}}})
	})
	mux.HandleFunc("GET /api/entry", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("ref") != "e01" {
			t.Errorf("ref = %q", r.URL.Query().Get("ref"))
		}
		if c, err := r.Cookie("atrace_session"); err != nil || c.Value != "owner-token" {
			t.Errorf("cookie not preserved: %v", err)
		}
		_ = json.NewEncoder(w).Encode(webEntry{Ref: "e01", Type: "Create", Actor: "Alice", Post: &webPost{Content: "entry content"}, Replies: []webReply{{Author: "Bob", Content: "comment"}}})
	})
	markdown := registerWebMarkdown(mux)
	request := func(path string) (*httptest.ResponseRecorder, bool) {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.AddCookie(&http.Cookie{Name: "atrace_session", Value: "owner-token"})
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
	query := w.Body.String()[strings.LastIndex(w.Body.String(), "index.md?")+len("index.md?"):]
	query, _, _ = strings.Cut(query, ")")
	values, err := url.ParseQuery(query)
	if err != nil || values.Get("after") != "e03" || values.Get("q") != "needle" || values.Get("limit") != "1" {
		t.Fatalf("pagination filters were not retained: %v (%v)", values, err)
	}
}

func TestConversationMarkdown(t *testing.T) {
	var c webEntry
	if err := json.Unmarshal([]byte(`{"type":"Chat","chatKind":"ai","post":{"title":"A title"},"meta":{"platform":"Example","device":"laptop","cwd":"/Users/alex/project","environment":"secret"},"messageCount":3,"createdAt":"2026-12-14T15:00:00Z","updatedAt":"2026-12-14T16:11:00Z","chatSelf":"alex","replies":[{"isSelf":true,"published":"2026-12-14T15:50:00Z","content":"hello </user>\n\n\n\nworld"},{"published":"2026-12-14T15:51:00Z","kind":"event","tools":["a","b"]},{"published":"2026-12-14T15:52:00Z","kind":"event","tools":["a"]},{"published":"2026-12-14T15:53:00Z","content":"answer"},{"published":"2026-12-14T16:00:00Z","content":"next day"},{"published":"2026-12-14T16:10:00Z","content":"ten minutes"},{"published":"2026-12-14T16:21:00Z","content":"later"}]}`), &c); err != nil {
		t.Fatal(err)
	}
	got := webConversationMarkdown(c)
	for _, want := range []string{"类型: 对话", "平台: Example", "位置: laptop:/Users/alex/project", `开始: "2026-12-14 23:00"`, `更新: "2026-12-15 00:11"`, "消息: 3", "# A title", "<user>\nhello <\\/user>\n\nworld\n</user>", "*调用了 3 次工具：a、b*", "*2026-12-15 00:00*", "*2026-12-15 00:21*"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
	for _, unwanted := range []string{"secret", "**alex**", "**Example**", "*2026-12-14 23:50*", "*2026-12-15 00:10*"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("unexpected %q in %s", unwanted, got)
		}
	}
	c.ChatKind = "group"
	c.Post.Title = ""
	c.Meta = json.RawMessage(`{"platform":"Example","device":"laptop"}`)
	c.Replies[3].Author = "peer"
	got = webConversationMarkdown(c)
	for _, want := range []string{"位置: laptop\n", "# Example", "**alex**：", "**peer**：answer"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
	c.Meta = json.RawMessage(`{"platform":"Example","cwd":"/Users/alex/project"}`)
	if got = webConversationMarkdown(c); !strings.Contains(got, "位置: /Users/alex/project\n") {
		t.Fatal(got)
	}
}

func TestIndexMarkdownTellsAnAIHowToReadIt(t *testing.T) {
	d := t.TempDir()
	s, err := store.Open(filepath.Join(d, "db"), filepath.Join(d, "blobs"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	mux := http.NewServeMux()
	RegisterWebUI(mux, s, d, false, SiteConfig{})
	get := func(path, accept string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", path, nil)
		r.Host = "archive.example"
		if accept != "" {
			r.Header.Set("Accept", accept)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	for _, want := range []string{"http://archive.example/index.md?q=", "regex=1", "types=", "http://archive.example/<标识>.md", "Accept: text/markdown"} {
		if body := get("/index.md", "").Body.String(); !strings.Contains(body, want) {
			t.Errorf("the guide lacks %q: %s", want, body)
		}
	}
	// the page address answers with Markdown for a program that asks for it, and with the page for a browser
	if w := get("/", "text/markdown"); !strings.HasPrefix(w.Header().Get("Content-Type"), "text/markdown") || !strings.Contains(w.Body.String(), "给读这个页面的程序") || w.Header().Get("Vary") != "Accept" {
		t.Errorf("markdown for /: %s %q", w.Header().Get("Content-Type"), w.Body.String())
	}
	if w := get("/", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8"); strings.HasPrefix(w.Header().Get("Content-Type"), "text/markdown") {
		t.Error("a browser got Markdown")
	}
	if w := get("/", "text/markdown;q=0.5, text/html"); strings.HasPrefix(w.Header().Get("Content-Type"), "text/markdown") {
		t.Error("html was wanted more and Markdown won")
	}
	if w := get("/", "text/markdown, text/html;q=0.5"); !strings.HasPrefix(w.Header().Get("Content-Type"), "text/markdown") {
		t.Error("Markdown was wanted more and lost")
	}
}
