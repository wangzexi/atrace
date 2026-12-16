package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func webSettingsHandler(t *testing.T, site SiteConfig) http.Handler {
	t.Helper()
	mux := http.NewServeMux()
	registerWebSettings(mux, site, func(r *http.Request) bool {
		return r.Header.Get("X-Owner") == "yes"
	})
	return mux
}

func settingsRequest(h http.Handler, method, path, body string, owner bool) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if owner {
		r.Header.Set("X-Owner", "yes")
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestWebSiteSettingsReadAndPersist(t *testing.T) {
	file := filepath.Join(t.TempDir(), "state", "site.json")
	site := SiteConfig{Title: "Default", Footer: "<p>Configured</p>", File: file}
	h := webSettingsHandler(t, site)

	w := settingsRequest(h, http.MethodGet, "/api/site", "", false)
	var got map[string]any
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &got) != nil {
		t.Fatalf("GET /api/site = %d %s", w.Code, w.Body.String())
	}
	if got["title"] != "Default" || got["footer"] != "<p>Configured</p>" || got["owner"] != false {
		t.Fatalf("initial site settings = %#v", got)
	}

	w = settingsRequest(h, http.MethodPut, "/admin/settings", `{"title":"  New title  "}`, true)
	if w.Code != http.StatusNoContent {
		t.Fatalf("PUT title = %d %s", w.Code, w.Body.String())
	}
	w = settingsRequest(h, http.MethodPut, "/admin/settings/footer", `{"html":"<p>Saved</p>"}`, true)
	var savedFooter struct {
		HTML string `json:"html"`
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &savedFooter) != nil || savedFooter.HTML != "<p>Saved</p>" {
		t.Fatalf("PUT footer = %d %s", w.Code, w.Body.String())
	}

	// A newly registered handler must load persisted values instead of startup defaults.
	w = settingsRequest(webSettingsHandler(t, SiteConfig{Title: "Old default", File: file}), http.MethodGet, "/api/site", "", true)
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &got) != nil {
		t.Fatalf("GET persisted site settings = %d %s", w.Code, w.Body.String())
	}
	if got["title"] != "New title" || got["footer"] != "<p>Saved</p>" || got["owner"] != true {
		t.Fatalf("persisted site settings = %#v", got)
	}
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("settings file mode = %o, want 600", info.Mode().Perm())
	}
}

func TestWebSiteSettingsRejectInvalidAndUnauthorizedWrites(t *testing.T) {
	h := webSettingsHandler(t, SiteConfig{Title: "Default"})
	for _, tc := range []struct {
		method, path, body string
		owner              bool
		want               int
	}{
		{http.MethodPut, "/admin/settings", `{"title":"Updated"}`, false, http.StatusUnauthorized},
		{http.MethodPut, "/admin/settings", `{"title":"  "}`, true, http.StatusBadRequest},
		{http.MethodPut, "/admin/settings", `{"title":"` + strings.Repeat("界", 81) + `"}`, true, http.StatusBadRequest},
		{http.MethodPut, "/admin/settings/footer", `{"html":"<p>no</p>"}`, false, http.StatusUnauthorized},
		{http.MethodPut, "/admin/settings/footer", `{}`, true, http.StatusBadRequest},
		{http.MethodPut, "/admin/settings/footer", `{"html":"` + strings.Repeat("x", 4097) + `"}`, true, http.StatusBadRequest},
	} {
		w := settingsRequest(h, tc.method, tc.path, tc.body, tc.owner)
		if w.Code != tc.want {
			t.Errorf("%s %s owner=%v = %d, want %d (%s)", tc.method, tc.path, tc.owner, w.Code, tc.want, w.Body.String())
		}
	}
}

func TestSanitizeWebFooter(t *testing.T) {
	got, err := sanitizeWebFooter(`<p>Hello <script>alert(1)</script><a href="javascript:alert(1)" onclick="x">bad</a><a href="https://example.com" target="_blank">ok</a></p>`)
	if err != nil {
		t.Fatal(err)
	}
	want := `<p>Hello bad<a href="https://example.com" target="_blank" rel="noopener noreferrer">ok</a></p>`
	if got != want {
		t.Fatalf("sanitizeWebFooter() = %q, want %q", got, want)
	}
}
