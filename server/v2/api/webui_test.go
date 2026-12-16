package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	// the entry of a conversation only says what it is; the transcript is read from the conversation
	w := get(mux, "/api/entry?ref=c01")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"source":"ai"`) || !strings.Contains(w.Body.String(), `"type":"Chat"`) || strings.Contains(w.Body.String(), "answer") {
		t.Fatal(w.Code, w.Body.String())
	}
	if w = get(mux, "/api/conversations/1"); w.Code != 200 || !strings.Contains(w.Body.String(), "answer") || strings.Contains(w.Body.String(), "inactive") {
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
	w = get(visitor, "/api/conversations/1")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "revised answer") || strings.Contains(w.Body.String(), "inactive") || strings.Contains(w.Body.String(), `"nativeId":"s"`) {
		t.Fatal(w.Code, w.Body.String())
	}
	if w = get(visitor, "/api/entry?ref=c01"); w.Code != 200 || strings.Contains(w.Body.String(), `"id":"s"`) {
		t.Fatal(w.Code, w.Body.String())
	}
	if md := get(visitor, "/c01.md"); md.Code != 200 || !strings.HasPrefix(md.Header().Get("Content-Type"), "text/markdown") || !strings.Contains(md.Body.String(), "revised answer") {
		t.Fatal(md.Code, md.Body.String())
	}
	if md := get(visitor, "/index.md?types=Chat"); md.Code != 200 || !strings.Contains(md.Body.String(), "Chat") {
		t.Fatal(md.Code, md.Body.String())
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
	// a day of a conversation is a card, not an address: it carries its day, and the page is /c1#<day>
	if page.Entries[0].Day != "20261214" || page.Entries[0].URL != "/c01" {
		t.Fatal(w.Body.String())
	}
	if w = get("/api/entry?ref=d1-20261214"); w.Code != 404 {
		t.Fatal("a day of a conversation answered as an address", w.Code)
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

// Everything below is private. One secret word sits in each private place; a visitor, however they ask
// (lists, search, one entry, a conversation, files, Markdown), must never meet one of them.
func TestVisitorNeverMeetsAPrivateWord(t *testing.T) {
	d := t.TempDir()
	s, err := store.Open(filepath.Join(d, "db"), filepath.Join(d, "blobs"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	hash := func(content string) string {
		sum := sha256.Sum256([]byte(content))
		h := hex.EncodeToString(sum[:])
		if _, e := s.PutBlob(h, strings.NewReader(content)); e != nil {
			t.Fatal(e)
		}
		return h
	}
	privateImage, draft, publicImage := hash("PRIVATEIMAGE"), hash("DRAFTFILE"), hash("PUBLICIMAGE")
	secrets := []string{"SECRETPOST", "SECRETSTRANGER", "SECRETOWNERREPLY", "SECRETQUOTED", "SECRETHIDDEN", "SECRETTITLE", "SECRETCHAT", "SECRETDEVICE", "SECRETCWD", "SECRETSESSION", "SECRETNAMEDPERSON", "PRIVATEIMAGE", "DRAFTFILE", "SECRETLIKE"}
	meta := json.RawMessage(`{"platform":"codex","device":"SECRETDEVICE","cwd":"/SECRETCWD","environment":"SECRETDEVICE"}`)
	err = s.PutBatch(ctx, "admin", []store.PutRecord{
		{Type: "container", Source: "x", NativeID: "public", Kind: "feed"},
		{Type: "container", Source: "codex-laptop", NativeID: "SECRETSESSION-open", Kind: "ai", Title: "open chat", Meta: meta},
		{Type: "container", Source: "codex-laptop", NativeID: "SECRETSESSION-shut", Kind: "ai", Title: "SECRETTITLE", Meta: meta},
		{Type: "account", Source: "x", NativeID: "me", Name: "Me", IsSelf: true},
		{Type: "account", Source: "x", NativeID: "stranger", Name: "SECRETNAMEDPERSON"},
		{Type: "account", Source: "codex-laptop", NativeID: "user", Name: "user", IsSelf: true},
		{Type: "account", Source: "codex-laptop", NativeID: "assistant", Name: "assistant"},
		{Type: "entry", Source: "x", NativeID: "pub", ContainerNativeID: "public", ActorNativeID: "me", Kind: "post", Text: "open post", TS: 1, ObservedAt: 1, Blobs: []store.PutBlob{{Kind: "image", SHA256: publicImage}, {Kind: "draft", SHA256: draft, Idx: 1}}},
		{Type: "entry", Source: "x", NativeID: "private", ContainerNativeID: "public", ActorNativeID: "me", Kind: "post", Text: "SECRETPOST", TS: 2, ObservedAt: 1, Blobs: []store.PutBlob{{Kind: "image", SHA256: privateImage}}},
		{Type: "entry", Source: "x", NativeID: "stranger-reply", ContainerNativeID: "public", ActorNativeID: "stranger", Kind: "comment", RefNativeID: "pub", Text: "SECRETSTRANGER", TS: 3, ObservedAt: 1},
		{Type: "entry", Source: "x", NativeID: "owner-reply", ContainerNativeID: "public", ActorNativeID: "me", Kind: "comment", RefNativeID: "pub", Text: "SECRETOWNERREPLY", TS: 4, ObservedAt: 1},
		{Type: "entry", Source: "x", NativeID: "quoted", ContainerNativeID: "public", ActorNativeID: "stranger", Kind: "post", Text: "SECRETQUOTED", TS: 5, ObservedAt: 1},
		{Type: "entry", Source: "x", NativeID: "repost", ContainerNativeID: "public", ActorNativeID: "me", Kind: "repost", RefNativeID: "quoted", Text: "my repost", TS: 6, ObservedAt: 1},
		{Type: "entry", Source: "x", NativeID: "hidden", ContainerNativeID: "public", ActorNativeID: "me", Kind: "post", Text: "SECRETHIDDEN", TS: 7, ObservedAt: 1, State: "gone"},
		{Type: "entry", Source: "x", NativeID: "like", ContainerNativeID: "public", ActorNativeID: "me", Kind: "like", RefNativeID: "quoted", Text: "SECRETLIKE", TS: 8, ObservedAt: 1},
		{Type: "entry", Source: "codex-laptop", NativeID: "o1", ContainerNativeID: "SECRETSESSION-open", ActorNativeID: "user", Kind: "message", Text: "open question", TS: 9, ObservedAt: 1},
		{Type: "entry", Source: "codex-laptop", NativeID: "s1", ContainerNativeID: "SECRETSESSION-shut", ActorNativeID: "user", Kind: "message", Text: "SECRETCHAT", TS: 10, ObservedAt: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	entryID := func(native string) int64 {
		source := "x"
		if native == "o1" || native == "s1" {
			source = "codex-laptop"
		}
		n, e := s.EntryID(ctx, source, native)
		if e != nil {
			t.Fatal(native, e)
		}
		return n
	}
	for _, native := range []string{"pub", "repost"} {
		if _, err = s.PublishEntry(ctx, entryID(native), ""); err != nil {
			t.Fatal(native, err)
		}
	}
	// the repost publishes what it reposts, so "SECRETQUOTED" is public by the owner's own rule; unpublish it
	// to keep this test about what stays private
	quotedRef, _, err := s.WebPublication(ctx, "entry", entryID("quoted"))
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Unpublish(ctx, quotedRef, true); err != nil {
		t.Fatal(err)
	}
	if _, err = s.PublishContainer(ctx, 2, ""); err != nil {
		t.Fatal(err)
	}
	if err = s.WebSetHidden(ctx, entryID("hidden"), true, false); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(d, "web")
	if err = os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	visitor := http.NewServeMux()
	RegisterWebUI(visitor, s, dir, false, SiteConfig{})
	var paths []string
	for _, types := range []string{"", "Create", "Create,Reply,Announce,Like,Add,Chat", "Chat", "Announce", "Like"} {
		paths = append(paths, "/api/entries?types="+types, "/index.md?types="+types)
		for _, q := range append([]string{"open", "post", "chat"}, secrets...) {
			paths = append(paths, "/api/entries?types="+types+"&q="+q, "/api/entries?types="+types+"&q="+q+"&regex=1", "/index.md?types="+types+"&q="+q)
		}
	}
	for id := 1; id <= 6; id++ {
		paths = append(paths, fmt.Sprintf("/api/entry?ref=e%02d", id), fmt.Sprintf("/api/entry?ref=c%02d", id), fmt.Sprintf("/api/conversations/%d", id), fmt.Sprintf("/e%02d.md", id), fmt.Sprintf("/c%02d.md", id))
		for _, day := range []string{"19700101", "19700102"} {
			paths = append(paths, fmt.Sprintf("/api/entry?ref=d%d-%s", id, day))
		}
	}
	for id := 1; id <= 20; id++ {
		paths = append(paths, fmt.Sprintf("/api/entry?ref=e%02d", id), fmt.Sprintf("/e%02d.md", id))
	}
	for _, h := range []string{privateImage, draft} {
		paths = append(paths, "/files/"+h)
	}
	paths = append(paths, "/api/site", "/api/conversations", "/admin/sources", "/c02.md?branches=true", "/api/conversations/2?branches=true")
	for _, path := range paths {
		w := httptest.NewRecorder()
		visitor.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		// a search for a private word finds nothing: an answer that merely returns some public post tells the
		// visitor that the word exists somewhere out of sight
		for _, secret := range secrets {
			if strings.Contains(path, "&q="+secret) && strings.HasPrefix(path, "/api/entries") && !strings.Contains(w.Body.String(), `"entries":[]`) {
				t.Fatalf("%s found something: %s", path, w.Body.String())
			}
		}
		for _, secret := range secrets {
			if strings.Contains(w.Body.String(), secret) {
				t.Fatalf("%s leaks %s: %s", path, secret, w.Body.String())
			}
		}
	}
	// and what is public stays readable
	for path, want := range map[string]string{"/api/entry?ref=e" + fmt.Sprintf("%02d", entryID("pub")): "open post", "/api/conversations/2": "open question", "/files/" + publicImage: "PUBLICIMAGE"} {
		w := httptest.NewRecorder()
		visitor.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 200 || !strings.Contains(w.Body.String(), want) {
			t.Fatalf("%s lost %q: %d %s", path, want, w.Code, w.Body.String())
		}
	}
}

func TestTakingAwayAPostWithPublicAnswersAsksFirst(t *testing.T) {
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
		{Type: "entry", Source: "x", NativeID: "root", ContainerNativeID: "public", ActorNativeID: "me", Kind: "post", Text: "root", TS: 1, ObservedAt: 1},
		{Type: "entry", Source: "x", NativeID: "answer", ContainerNativeID: "public", ActorNativeID: "me", Kind: "comment", RefNativeID: "root", Text: "answer", TS: 2, ObservedAt: 1},
		{Type: "entry", Source: "x", NativeID: "liked", ContainerNativeID: "public", ActorNativeID: "me", Kind: "like", RefNativeID: "answer", TS: 3, ObservedAt: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	answer, _ := s.EntryID(ctx, "x", "answer")
	root, _ := s.EntryID(ctx, "x", "root")
	liked, _ := s.EntryID(ctx, "x", "liked")
	// publishing a like publishes what is liked, and that publishes what it answers
	if _, err = s.PublishEntry(ctx, liked, ""); err != nil {
		t.Fatal(err)
	}
	for native, id := range map[string]int64{"root": root, "answer": answer, "liked": liked} {
		if ref, _, e := s.WebPublication(ctx, "entry", id); e != nil || ref == "" {
			t.Fatalf("%s is not public (%v)", native, e)
		}
	}
	mux := http.NewServeMux()
	RegisterWebUI(mux, s, d, true, SiteConfig{})
	patch := func(body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("PATCH", fmt.Sprintf("/admin/entry/e%02d", root), strings.NewReader(body)))
		return w
	}
	w := patch(`{"public":false}`)
	if w.Code != 409 || !strings.Contains(w.Body.String(), `"public_dependents"`) || !strings.Contains(w.Body.String(), `"count":1`) {
		t.Fatalf("expected to be asked first: %d %s", w.Code, w.Body.String())
	}
	if ref, _, _ := s.WebPublication(ctx, "entry", root); ref == "" {
		t.Fatal("unpublished without being confirmed")
	}
	if w = patch(`{"public":false,"confirm":true}`); w.Code != 200 {
		t.Fatalf("confirmed: %d %s", w.Code, w.Body.String())
	}
	if ref, _, _ := s.WebPublication(ctx, "entry", root); ref != "" {
		t.Fatal("still public after confirming")
	}
	// the leaf has nothing pointing at it
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("PATCH", fmt.Sprintf("/admin/entry/e%02d", liked), strings.NewReader(`{"public":false}`)))
	if w.Code != 200 {
		t.Fatalf("leaf: %d %s", w.Code, w.Body.String())
	}
	if ref, _, _ := s.WebPublication(ctx, "entry", answer); ref != "" {
		if err = s.Unpublish(ctx, ref, true); err != nil {
			t.Fatal(err)
		}
	}
	// publishing the like over the web says what else was published with it, so the page can show it
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("PATCH", fmt.Sprintf("/admin/entry/e%02d", liked), strings.NewReader(`{"public":true}`)))
	if w.Code != 200 || !strings.Contains(w.Body.String(), fmt.Sprintf("e%02d", root)) || !strings.Contains(w.Body.String(), fmt.Sprintf("e%02d", answer)) {
		t.Fatalf("also: %d %s", w.Code, w.Body.String())
	}
	if _, err = s.PublishEntry(ctx, liked, ""); err == nil {
		// liked is public again: a second PublishEntry is a duplicate and must fail, nothing else
		t.Fatal("published twice")
	}
	// the same rule on the core API
	core := NewHandlerWithOptions(s, true)
	answerRef, _, _ := s.WebPublication(ctx, "entry", answer)
	do := func(method, path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		core.ServeHTTP(w, httptest.NewRequest(method, path, nil))
		return w
	}
	if w := do("DELETE", "/v1/publish/"+answerRef); w.Code != 409 {
		t.Fatalf("core unpublish: %d %s", w.Code, w.Body.String())
	}
	if w := do("POST", fmt.Sprintf("/v1/entries/%d/delete", answer)); w.Code != 409 {
		t.Fatalf("core delete: %d %s", w.Code, w.Body.String())
	}
	if w := do("DELETE", "/v1/publish/"+answerRef+"?confirm=true"); w.Code != 200 {
		t.Fatalf("core unpublish confirmed: %d %s", w.Code, w.Body.String())
	}
}
