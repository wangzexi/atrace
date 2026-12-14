package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wangzexi/atrace/server/v2/store"
)

func webRegressionSetup(t *testing.T, records []store.PutRecord) (*store.Store, http.Handler) {
	t.Helper()
	dir := t.TempDir()
	s, err := store.Open(filepath.Join(dir, "db"), filepath.Join(dir, "blobs"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if err := s.PutBatch(context.Background(), "admin", records); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	RegisterWebUI(mux, s, dir, "", true, SiteConfig{})
	return s, mux
}

func webRegressionRequest(h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
	return w
}

func webRegressionEntries(t *testing.T, h http.Handler, path string) []webEntry {
	t.Helper()
	w := webRegressionRequest(h, http.MethodGet, path, "")
	if w.Code != http.StatusOK {
		t.Fatalf("GET %s = %d: %s", path, w.Code, w.Body.String())
	}
	var page struct {
		Entries []webEntry `json:"entries"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	return page.Entries
}

func TestWebHideOnlyRemovedFeedEntriesAndRestore(t *testing.T) {
	records := []store.PutRecord{
		{Type: "container", Source: "feed", NativeID: "home", Kind: "feed"},
		{Type: "account", Source: "feed", NativeID: "owner", Name: "Owner", IsSelf: true},
		{Type: "entry", Source: "feed", NativeID: "gone", ContainerNativeID: "home", ActorNativeID: "owner", Kind: "post", Text: "removed by platform", State: "gone", TS: 3},
		{Type: "entry", Source: "feed", NativeID: "undone", ContainerNativeID: "home", ActorNativeID: "owner", Kind: "post", Text: "withdrawn", State: "undone", TS: 2},
		{Type: "entry", Source: "feed", NativeID: "live", ContainerNativeID: "home", ActorNativeID: "owner", Kind: "post", Text: "still live", State: "live", TS: 1},
	}
	_, h := webRegressionSetup(t, records)
	for _, ref := range []string{"e01", "e02"} {
		w := webRegressionRequest(h, http.MethodPatch, "/admin/entry/"+ref, `{"hidden":true}`)
		if w.Code != http.StatusNoContent {
			t.Errorf("hide %s = %d: %s", ref, w.Code, w.Body.String())
			continue
		}
		for _, entry := range webRegressionEntries(t, h, "/api/entries") {
			if entry.Ref == ref {
				t.Errorf("hidden %s remained in the list", ref)
			}
		}
		w = webRegressionRequest(h, http.MethodGet, "/api/entry?ref="+url.QueryEscape(ref), "")
		if w.Code != http.StatusNotFound {
			t.Errorf("hidden detail %s = %d, want 404: %s", ref, w.Code, w.Body.String())
		}
		w = webRegressionRequest(h, http.MethodPatch, "/admin/entry/"+ref, `{"hidden":false}`)
		if w.Code != http.StatusNoContent {
			t.Errorf("restore %s = %d: %s", ref, w.Code, w.Body.String())
			continue
		}
		found := false
		for _, entry := range webRegressionEntries(t, h, "/api/entries") {
			found = found || entry.Ref == ref
		}
		if !found {
			t.Errorf("restored %s did not return to the list", ref)
		}
	}
	w := webRegressionRequest(h, http.MethodPatch, "/admin/entry/e03", `{"hidden":true}`)
	if w.Code == http.StatusNoContent {
		t.Error("hiding a live entry unexpectedly succeeded")
	}
	foundLive := false
	for _, entry := range webRegressionEntries(t, h, "/api/entries") {
		foundLive = foundLive || entry.Ref == "e03"
	}
	if !foundLive {
		t.Error("live entry disappeared after a rejected hide")
	}
}

func TestWebChatRegexSearchIncludesLaterTurnsAndKeepsSourcesSeparate(t *testing.T) {
	base := time.Date(2026, time.January, 7, 10, 0, 0, 0, time.UTC).UnixMilli()
	records := []store.PutRecord{}
	for _, source := range []string{"alpha", "beta"} {
		container := store.PutRecord{Type: "container", Source: source, NativeID: "same-native-session", Kind: "ai", Title: source + " chat", HeadNativeID: "turn-11", CreatedAt: base}
		if source == "beta" {
			container.HeadNativeID = "turn-3"
		}
		records = append(records, container, store.PutRecord{Type: "account", Source: source, NativeID: "self", Name: source + " actor", IsSelf: true})
		turns := 11
		if source == "beta" {
			turns = 3
		}
		for i := 1; i <= turns; i++ {
			text := fmt.Sprintf("%s turn %02d", source, i)
			if source == "alpha" && i == 11 {
				text += " late-regex-marker"
			}
			records = append(records, store.PutRecord{Type: "entry", Source: source, NativeID: fmt.Sprintf("turn-%d", i), ContainerNativeID: "same-native-session", ActorNativeID: "self", Kind: "message", Text: text, TS: base + int64(i)*1000})
		}
	}
	_, h := webRegressionSetup(t, records)

	path := "/api/entries?types=Chat&q=" + url.QueryEscape("late-regex-marker") + "&regex=1"
	matched := webRegressionEntries(t, h, path)
	if len(matched) != 1 || matched[0].Post == nil || matched[0].Post.Author != "alpha" {
		t.Fatalf("regex search for turn 11 returned %#v", matched)
	}

	cards := webRegressionEntries(t, h, "/api/entries?types=Chat")
	if len(cards) != 2 {
		t.Fatalf("got %d chat day cards, want two: %#v", len(cards), cards)
	}
	seen := map[string]bool{}
	for _, card := range cards {
		if card.Post == nil {
			t.Fatalf("chat card has no post: %#v", card)
		}
		source := card.Post.Author
		seen[source] = true
		if len(card.Replies) == 0 {
			t.Fatalf("%s card has no turns", source)
		}
		for _, reply := range card.Replies {
			if !strings.HasPrefix(reply.Content, source+" turn ") {
				t.Errorf("%s card contains another source's turn: %q", source, reply.Content)
			}
		}
	}
	if !seen["alpha"] || !seen["beta"] {
		t.Fatalf("same-day cards lost a source: %#v", seen)
	}
}

func TestWebPlainSearchMatchesFeedTitleAndAuthor(t *testing.T) {
	records := []store.PutRecord{
		{Type: "container", Source: "feed", NativeID: "home", Kind: "feed"},
		{Type: "account", Source: "feed", NativeID: "title-owner", Name: "Title Owner", IsSelf: true},
		{Type: "account", Source: "feed", NativeID: "foreign-author", Name: "distinctive-author-token"},
		{Type: "entry", Source: "feed", NativeID: "foreign-post", ContainerNativeID: "home", ActorNativeID: "foreign-author", Kind: "post", Text: "foreign text", TS: 3},
		{Type: "entry", Source: "feed", NativeID: "title-entry", ContainerNativeID: "home", ActorNativeID: "title-owner", Kind: "post", Text: "title body", Attrs: json.RawMessage(`{"name":"distinctive-title-token"}`), TS: 2},
		{Type: "entry", Source: "feed", NativeID: "author-entry", ContainerNativeID: "home", ActorNativeID: "title-owner", Kind: "like", RefNativeID: "foreign-post", TS: 1},
	}
	_, h := webRegressionSetup(t, records)
	for _, token := range []string{"distinctive-title-token", "distinctive-author-token"} {
		entries := webRegressionEntries(t, h, "/api/entries?q="+url.QueryEscape(token))
		if len(entries) != 1 {
			t.Errorf("search %q returned %d entries: %#v", token, len(entries), entries)
		}
	}
}
