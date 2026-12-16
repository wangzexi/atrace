package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wangzexi/atrace/server/v2/store"
)

func TestWebUIConversationOwnerAndVisitor(t *testing.T) {
	d := t.TempDir()
	s, err := store.Open(filepath.Join(d, "db"), filepath.Join(d, "blobs"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	head := "two"
	ctx := context.Background()
	err = s.PutBatch(ctx, "admin", []store.PutRecord{{Type: "container", Source: "ai", NativeID: "s", Kind: "ai", Title: "Chat", HeadNativeID: head}, {Type: "entry", Source: "ai", NativeID: "one", Kind: "message", ContainerNativeID: "s", ActorNativeID: "user", Text: "question", TS: 1}, {Type: "entry", Source: "ai", NativeID: "two", Kind: "message", ContainerNativeID: "s", ActorNativeID: "assistant", RefNativeID: "one", Text: "answer", TS: 2}, {Type: "entry", Source: "ai", NativeID: "other", Kind: "message", ContainerNativeID: "s", ActorNativeID: "assistant", Text: "inactive", TS: 3}})
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(d, "web")
	if err = os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "index.html"), []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	RegisterWebUI(mux, s, dir, true, SiteConfig{})
	get := func(h http.Handler, path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w
	}
	if w := get(mux, "/c01"); w.Code != 200 || w.Body.String() != "original" {
		t.Fatal(w.Code, w.Body.String())
	}
	w := get(mux, "/api/entry?ref=c01")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"source":"ai"`) || !strings.Contains(w.Body.String(), "answer") || strings.Contains(w.Body.String(), "inactive") {
		t.Fatal(w.Code, w.Body.String())
	}
	visitor := http.NewServeMux()
	RegisterWebUI(visitor, s, dir, false, SiteConfig{})
	for _, path := range []string{"/api/entry?ref=c01", "/api/conversations/1", "/c01.md"} {
		if w := get(visitor, path); w.Code != 404 {
			t.Fatalf("%s before publishing: %d", path, w.Code)
		}
	}
	if _, err = s.PublishContainer(ctx, 1, ""); err != nil {
		t.Fatal(err)
	}
	// one database, two views: what the owner changes later, the visitor sees
	if err = s.PutBatch(ctx, "admin", []store.PutRecord{{Type: "entry", Source: "ai", NativeID: "two", Kind: "message", ContainerNativeID: "s", ActorNativeID: "assistant", RefNativeID: "one", Text: "revised answer", TS: 2, ObservedAt: 1}}); err != nil {
		t.Fatal(err)
	}
	w = get(visitor, "/api/entry?ref=c01")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "revised answer") || strings.Contains(w.Body.String(), "inactive") || strings.Contains(w.Body.String(), `"id":"s"`) {
		t.Fatal(w.Code, w.Body.String())
	}
	if md := get(visitor, "/c01.md"); md.Code != 200 || !strings.HasPrefix(md.Header().Get("Content-Type"), "text/markdown") || !strings.Contains(md.Body.String(), "revised answer") {
		t.Fatal(md.Code, md.Body.String())
	}
	if md := get(visitor, "/index.md?types=Chat"); md.Code != 200 || !strings.Contains(md.Body.String(), "Chat") {
		t.Fatal(md.Code, md.Body.String())
	}
	var v webEntry
	if err = json.Unmarshal(w.Body.Bytes(), &v); err != nil || v.Source != "ai" || len(v.Replies) != 1 {
		t.Fatal(err, w.Body.String())
	}
}

func TestPutRawSidecarAfterCommit(t *testing.T) {
	d := t.TempDir()
	s, err := store.Open(filepath.Join(d, "db"), filepath.Join(d, "blobs"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	h := NewHandlerWithRaw(s, true, filepath.Join(d, "raw"))
	put := func(body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("POST", "/v1/put", strings.NewReader(body)))
		return w
	}
	w := put(`{"type":"container","source":"test","native_id":"a","kind":"ai","observed_at":0,"raw":{"original":true}}`)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if _, err = os.Stat(filepath.Join(d, "raw", "test", "1970-01.jsonl.gz")); err != nil {
		t.Fatal(err)
	}
	w = put(`{"type":"entry","source":"test","native_id":"bad","container_native_id":"missing","actor_native_id":"u","kind":"message","raw":{"other":true}}`)
	if w.Code != 422 {
		t.Fatal(w.Code, w.Body.String())
	}
}

func TestWebDailySlicesAndConversations(t *testing.T) {
	d := t.TempDir()
	s, err := store.Open(filepath.Join(d, "db"), filepath.Join(d, "blobs"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	records := []store.PutRecord{
		{Type: "container", Source: "ai", NativeID: "chat", Kind: "ai", Title: "Example", HeadNativeID: "b", Meta: json.RawMessage(`{"cwd":"/Users/alex/project","platform":"Example","custom":"value"}`)},
		{Type: "account", Source: "ai", NativeID: "user", Name: "alex", IsSelf: true},
		{Type: "account", Source: "ai", NativeID: "bot", Name: "Helper"},
		{Type: "entry", Source: "ai", NativeID: "a", ContainerNativeID: "chat", ActorNativeID: "user", Kind: "message", Text: "first question", TS: 1767628800000},
		{Type: "entry", Source: "ai", NativeID: "b", ContainerNativeID: "chat", ActorNativeID: "bot", Kind: "message", Text: "answer", RefNativeID: "a", TS: 1797206400000},
		{Type: "entry", Source: "ai", NativeID: "branch", ContainerNativeID: "chat", ActorNativeID: "bot", Kind: "event", Text: "branch", TS: 1797206400001},
	}
	if err = s.PutBatch(ctx, "admin", records); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	RegisterWebUI(mux, s, d, true, SiteConfig{})
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w
	}
	w := get("/api/entries?types=Create")
	if w.Code != 200 || strings.Contains(w.Body.String(), "Example") {
		t.Fatal(w.Code, w.Body.String())
	}
	w = get("/api/entries?types=Chat")
	var page struct {
		Entries []webEntry `json:"entries"`
	}
	if err = json.Unmarshal(w.Body.Bytes(), &page); err != nil || len(page.Entries) != 2 {
		t.Fatal(err, w.Body.String())
	}
	if page.Entries[0].Ref != "d1-20261214" || page.Entries[1].Ref != "d1-20260106" || page.Entries[1].Post.Content != "first question" {
		t.Fatal(w.Body.String())
	}
	if page.Entries[0].Post.Content != "answer" || page.Entries[0].Published != "2026-12-14T00:00:00Z" || len(page.Entries[0].Replies) != 0 {
		t.Fatal(w.Body.String())
	}
	w = get("/api/entry?ref=d1-20261214")
	var entry webEntry
	if err = json.Unmarshal(w.Body.Bytes(), &entry); err != nil || len(entry.Replies) != 2 {
		t.Fatal(err, w.Body.String())
	}
	w = get("/api/conversations/1?branches=false")
	for _, want := range []string{`"custom":"value"`, `"cwd":"/Users/alex/project"`, `"chatSelf":"alex"`, `"chatPeer":"Helper"`} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("missing %s: %s", want, w.Body.String())
		}
	}
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"hasMultipleBranches":true`) || strings.Contains(w.Body.String(), `"text":"branch"`) {
		t.Fatal(w.Code, w.Body.String())
	}
	w = get("/api/conversations/1?branches=true")
	if !strings.Contains(w.Body.String(), `"text":"branch"`) {
		t.Fatal(w.Body.String())
	}
	w = get("/api/conversations?q=question")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Example") {
		t.Fatal(w.Code, w.Body.String())
	}
	visitor := http.NewServeMux()
	RegisterWebUI(visitor, s, d, false, SiteConfig{})
	w = httptest.NewRecorder()
	visitor.ServeHTTP(w, httptest.NewRequest("GET", "/api/conversations", nil))
	if w.Code != 401 {
		t.Fatal(w.Code)
	}
}

func TestVisitorSeesNothingAboutTheMachine(t *testing.T) {
	d := t.TempDir()
	s, err := store.Open(filepath.Join(d, "db"), filepath.Join(d, "blobs"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	meta := json.RawMessage(`{"platform":"codex","device":"studio-mac","cwd":"/home/secret/project","environment":{"os":"darwin"}}`)
	err = s.PutBatch(ctx, "admin", []store.PutRecord{
		{Type: "container", Source: "codex-studio", NativeID: "session-9f3", Kind: "ai", Title: "Chat", Meta: meta},
		{Type: "container", Source: "codex-studio", NativeID: "hidden", Kind: "ai", Title: "Hidden"},
		{Type: "entry", Source: "codex-studio", NativeID: "m1", Kind: "message", ContainerNativeID: "session-9f3", ActorNativeID: "user", Text: "hello", TS: 1, Attrs: json.RawMessage(`{"tools":["bash"]}`)},
		{Type: "entry", Source: "codex-studio", NativeID: "h1", Kind: "message", ContainerNativeID: "hidden", ActorNativeID: "user", Text: "unpublished words", TS: 2},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.PublishContainer(ctx, 1, ""); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(d, "web")
	if err = os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	visitor := http.NewServeMux()
	RegisterWebUI(visitor, s, dir, false, SiteConfig{})
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		visitor.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w
	}
	w := get("/api/conversations/1")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "hello") || !strings.Contains(w.Body.String(), "bash") {
		t.Fatal(w.Code, w.Body.String())
	}
	for _, secret := range []string{"studio-mac", "/home/secret", "session-9f3", "darwin"} {
		for _, path := range []string{"/api/conversations/1", "/api/entry?ref=c01", "/api/entries?types=Chat"} {
			if body := get(path).Body.String(); strings.Contains(body, secret) {
				t.Fatalf("%s leaks %q: %s", path, secret, body)
			}
		}
	}
	if w = get("/api/entries?types=Chat"); strings.Contains(w.Body.String(), "unpublished words") || strings.Contains(w.Body.String(), "Hidden") {
		t.Fatal(w.Body.String())
	}
	for _, path := range []string{"/api/conversations/2", "/api/entry?ref=c02", "/api/conversations"} {
		if w = get(path); w.Code != 404 && w.Code != 401 {
			t.Fatalf("%s: %d", path, w.Code)
		}
	}
}

func TestVisitorSeesOnlyPublishedReplies(t *testing.T) {
	d := t.TempDir()
	s, err := store.Open(filepath.Join(d, "db"), filepath.Join(d, "blobs"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	err = s.PutBatch(ctx, "admin", []store.PutRecord{
		{Type: "container", Source: "x", NativeID: "public", Kind: "feed"},
		{Type: "account", Source: "x", NativeID: "me", Name: "Me", IsSelf: true},
		{Type: "account", Source: "x", NativeID: "other", Name: "Other"},
		{Type: "entry", Source: "x", NativeID: "p", ContainerNativeID: "public", ActorNativeID: "me", Kind: "post", Text: "the post", TS: 1, ObservedAt: 1},
		{Type: "entry", Source: "x", NativeID: "c1", ContainerNativeID: "public", ActorNativeID: "other", Kind: "comment", RefNativeID: "p", Text: "stranger words", TS: 2, ObservedAt: 1},
		{Type: "entry", Source: "x", NativeID: "c2", ContainerNativeID: "public", ActorNativeID: "me", Kind: "comment", RefNativeID: "p", Text: "my public answer", TS: 3, ObservedAt: 1},
		{Type: "entry", Source: "x", NativeID: "c3", ContainerNativeID: "public", ActorNativeID: "me", Kind: "comment", RefNativeID: "p", Text: "my private answer", TS: 4, ObservedAt: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	id := func(native string) int64 {
		var n int64
		items, e := s.WebTimeline(ctx, 50, 0, store.WebFilter{Types: "Create,Reply"})
		if e != nil {
			t.Fatal(e)
		}
		for _, it := range items {
			if it.Entry != nil && it.Entry.NativeID == native {
				n = it.Entry.ID
			}
		}
		return n
	}
	if _, err = s.PublishEntry(ctx, id("c2"), ""); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(d, "web")
	if err = os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	visitor := http.NewServeMux()
	RegisterWebUI(visitor, s, dir, false, SiteConfig{})
	read := func(native string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		visitor.ServeHTTP(w, httptest.NewRequest("GET", "/api/entry?ref=e"+fmt.Sprintf("%02d", id(native)), nil))
		return w
	}
	// publishing my answer publishes the post it answers: the post is part of what the answer says
	if w := read("c2"); w.Code != 200 || !strings.Contains(w.Body.String(), "the post") {
		t.Fatal(w.Code, w.Body.String())
	}
	search := func(q string) string {
		w := httptest.NewRecorder()
		visitor.ServeHTTP(w, httptest.NewRequest("GET", "/api/entries?types=Create&q="+q, nil))
		return w.Body.String()
	}
	// a word that only a stranger's private reply holds must not find the post
	if got := search("stranger"); strings.Contains(got, "the post") {
		t.Fatal("search matched text the visitor cannot read:", got)
	}
	if got := search("public+answer"); !strings.Contains(got, "the post") {
		t.Fatal("search missed a public reply:", got)
	}
	w := read("p")
	body := w.Body.String()
	if w.Code != 200 || !strings.Contains(body, "my public answer") || strings.Contains(body, "stranger words") || strings.Contains(body, "my private answer") {
		t.Fatal(w.Code, body)
	}
}
