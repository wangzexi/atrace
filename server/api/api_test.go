package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/wangzexi/atrace/server/store"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestScopeAndPutFences(t *testing.T) {
	dir := t.TempDir()
	s, e := store.Open(filepath.Join(dir, "a.sqlite"), filepath.Join(dir, "blobs"))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	admin, _ := s.CreateToken("admin")
	feed, _ := s.CreateToken("read:feed")
	writer, _ := s.CreateToken("write:pi")
	sum := sha256.Sum256([]byte("private blob"))
	h := hex.EncodeToString(sum[:])
	if _, e = s.PutBlob(h, strings.NewReader("private blob")); e != nil {
		t.Fatal(e)
	}
	if e = s.PutBatch(context.Background(), "admin", []store.PutRecord{{Type: "container", Source: "pi", NativeID: "s", Kind: "session"}, {Type: "entry", Source: "pi", NativeID: "m", ContainerNativeID: "s", ActorNativeID: "me", Kind: "message", Text: "private secret", Blobs: []store.PutBlob{{Kind: "file", SHA256: h}}}}); e != nil {
		t.Fatal(e)
	}
	handler := NewHandler(s)
	request := func(method, path, token, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	if w := request("GET", "/v1/search?q=private", feed, ""); w.Code != 200 || strings.Contains(w.Body.String(), "private") {
		t.Fatalf("search %d %s", w.Code, w.Body.String())
	}
	if w := request("GET", "/v1/containers", feed, ""); w.Code != 200 || strings.Contains(w.Body.String(), "pi") {
		t.Fatalf("containers %d %s", w.Code, w.Body.String())
	}
	if w := request("GET", "/v1/blobs/"+h, feed, ""); w.Code != 403 {
		t.Fatalf("blob %d", w.Code)
	}
	if w := request("GET", "/v1/blobs/"+h, admin, ""); w.Code != 200 || w.Body.String() != "private blob" {
		t.Fatalf("admin blob %d", w.Code)
	}
	if w := request("HEAD", "/v1/blobs/"+h, writer, ""); w.Code != 200 {
		t.Fatalf("head %d", w.Code)
	}
	if w := request("GET", "/v1/timeline", "", ""); w.Code != http.StatusUnauthorized {
		t.Fatal(w.Code)
	}
	if w := request("POST", "/v1/put", writer, `{"type":"entry","source":"pi","native_id":"x","container_native_id":"missing","actor_native_id":"me","kind":"message"}`); w.Code != 422 || !strings.Contains(w.Body.String(), "missing_containers") {
		t.Fatalf("missing %d %s", w.Code, w.Body.String())
	}
	if w := request("POST", "/v1/put", writer, `{"type":"container","source":"other","native_id":"x","kind":"session"}`); w.Code != 403 {
		t.Fatalf("write scope %d", w.Code)
	}
}

func TestPublishDeleteRebuildAndConflict(t *testing.T) {
	dir := t.TempDir()
	s, e := store.Open(filepath.Join(dir, "a.sqlite"), filepath.Join(dir, "blobs"))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	token, e := s.CreateToken("admin")
	if e != nil {
		t.Fatal(e)
	}
	handler := NewHandler(s)
	visitor := http.NewServeMux()
	RegisterWebUI(visitor, s, dir, false, SiteConfig{})
	req := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	batch := `{"type":"container","source":"pi","native_id":"s","kind":"session","head_native_id":"m2"}
{"type":"container","source":"pi","native_id":"other","kind":"session"}
{"type":"entry","source":"pi","native_id":"m1","container_native_id":"s","actor_native_id":"me","kind":"message","text":"public root","observed_at":1}
{"type":"entry","source":"pi","native_id":"m2","container_native_id":"s","actor_native_id":"me","kind":"message","text":"remove this","ref_native_id":"m1","observed_at":1}`
	if w := req("POST", "/v1/put", batch); w.Code != 200 {
		t.Fatalf("put %d %s", w.Code, w.Body.String())
	}
	cs, e := s.ListContainers(context.Background(), "admin", "", 10)
	if e != nil {
		t.Fatal(e)
	}
	var cid int64
	for _, c := range cs {
		if c.NativeID == "s" {
			cid = c.ID
		}
	}
	entries, e := s.ReadContainerEntries(context.Background(), "admin", cid, false)
	if e != nil || len(entries) != 2 {
		t.Fatalf("entries %v %v", entries, e)
	}
	conflict := `{"type":"entry","source":"pi","native_id":"m1","container_native_id":"other","actor_native_id":"me","kind":"message","observed_at":2}`
	if w := req("POST", "/v1/put", conflict); w.Code != 409 {
		t.Fatalf("conflict %d %s", w.Code, w.Body.String())
	}
	w := req("POST", "/v1/publish", fmt.Sprintf(`{"container_id":%d}`, cid))
	if w.Code != 200 {
		t.Fatalf("publish %d %s", w.Code, w.Body.String())
	}
	var pub store.Publication
	if e = json.Unmarshal(w.Body.Bytes(), &pub); e != nil {
		t.Fatal(e)
	}
	if w = req("POST", fmt.Sprintf("/v1/entries/%d/delete", entries[1].ID), ""); w.Code != 200 {
		t.Fatalf("delete %d %s", w.Code, w.Body.String())
	}
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		visitor.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w
	}
	if w = get("/api/entry?ref=" + pub.Ref); w.Code != 200 || strings.Contains(w.Body.String(), "remove this") || !strings.Contains(w.Body.String(), "public root") {
		t.Fatalf("visitor view %d %s", w.Code, w.Body.String())
	}
	if w = req("DELETE", "/v1/publish/"+pub.Ref, ""); w.Code != 200 {
		t.Fatalf("unpublish %d", w.Code)
	}
	if w = get("/api/entry?ref=" + pub.Ref); w.Code != 404 {
		t.Fatalf("unpublished conversation still readable: %d", w.Code)
	}
}

func TestBrowserEndpoints(t *testing.T) {
	d := t.TempDir()
	s, err := store.Open(filepath.Join(d, "db"), filepath.Join(d, "blobs"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	records := []store.PutRecord{{Type: "container", Source: "x", NativeID: "public", Kind: "feed"}, {Type: "container", Source: "pi", NativeID: "chat", Kind: "session", Title: "Session", CreatedAt: 20, Meta: json.RawMessage(`{"cwd":"/work"}`)}, {Type: "account", Source: "x", NativeID: "a", Name: "Alice", IsSelf: true}, {Type: "entry", Source: "x", NativeID: "one", ContainerNativeID: "public", ActorNativeID: "a", Kind: "post", Text: "first", TS: 10, ObservedAt: 1}, {Type: "entry", Source: "x", NativeID: "two", ContainerNativeID: "public", ActorNativeID: "a", Kind: "like", RefNativeID: "one", TS: 30, ObservedAt: 1}}
	records = append(records, store.PutRecord{Type: "entry", Source: "pi", NativeID: "turn", ContainerNativeID: "chat", ActorNativeID: "user", Kind: "message", TS: 20, Text: "Session message"})
	if err = s.PutBatch(context.Background(), "admin", records); err != nil {
		t.Fatal(err)
	}
	h := NewHandlerWithOptions(s, true)
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
		return w
	}
	var items []store.BrowserItem
	if err = json.Unmarshal(get("/v1/timeline?limit=1&offset=0").Body.Bytes(), &items); err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Entry == nil || items[0].ActorName != "Alice" || items[0].TargetPreview != "first" {
		t.Fatalf("%+v", items)
	}
	if err = json.Unmarshal(get("/v1/timeline?limit=1&offset=1").Body.Bytes(), &items); err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Container == nil || !strings.Contains(items[0].Meta, `"cwd":"/work"`) {
		t.Fatalf("%+v", items)
	}
	if err = json.Unmarshal(get("/v1/timeline?source=x&kind=post").Body.Bytes(), &items); err != nil || len(items) != 1 || items[0].Entry.NativeID != "one" {
		t.Fatalf("%+v %v", items, err)
	}
	get("/v1/stats")
	get("/v1/publications")
	get("/v1/sessions")
	get("/v1/conversations")
}
