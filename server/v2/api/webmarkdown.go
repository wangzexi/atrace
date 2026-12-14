package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"time"
)

const webMarkdownType = "text/markdown; charset=utf-8"

// registerWebMarkdown returns a dispatcher for the Markdown views. The caller
// invokes it before the SPA file handler so unrelated paths can still fall
// through to the SPA. API reads are dispatched through the same mux, preserving
// its authorization, filters, and public visibility rules.
func registerWebMarkdown(mux *http.ServeMux) func(http.ResponseWriter, *http.Request) bool {
	return func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			return false
		}
		if r.URL.Path == "/index.md" {
			serveWebTimelineMarkdown(mux, w, r)
			return true
		}
		if strings.HasPrefix(r.URL.Path, "/") && !strings.Contains(strings.TrimPrefix(r.URL.Path, "/"), "/") && strings.HasSuffix(r.URL.Path, ".md") {
			ref := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/"), ".md")
			if ref != "" {
				serveWebEntryMarkdown(mux, w, r, ref)
				return true
			}
		}
		return false
	}
}

type webEntriesResponse struct {
	Entries []webEntry `json:"entries"`
	Next    string     `json:"next"`
	More    bool       `json:"more"`
}

func serveWebTimelineMarkdown(mux *http.ServeMux, w http.ResponseWriter, r *http.Request) {
	response := dispatchWebAPI(mux, r, "/api/entries", r.URL.Query())
	if response.Code < 200 || response.Code >= 300 {
		copyWebAPIResponse(w, response, r)
		return
	}
	var result webEntriesResponse
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		http.Error(w, "invalid entries response", http.StatusInternalServerError)
		return
	}
	var out strings.Builder
	var site struct{ Title string }
	if _, pattern := mux.Handler(&http.Request{Method: "GET", URL: &url.URL{Path: "/api/site"}}); pattern == "GET /api/site" {
		config := dispatchWebAPI(mux, r, "/api/site", nil)
		_ = json.Unmarshal(config.Body.Bytes(), &site)
	}
	if site.Title == "" {
		site.Title = "Atrace"
	}
	fmt.Fprintf(&out, "# %s\n\n", site.Title)
	for _, entry := range result.Entries {
		out.WriteString(webEntryMarkdown(entry, r, false))
	}
	if result.More && result.Next != "" {
		query := cloneValues(r.URL.Query())
		query.Set("after", result.Next)
		fmt.Fprintf(&out, "[下一页](%s/index.md?%s)\n", webMarkdownBase(r), query.Encode())
	} else if len(result.Entries) == 0 {
		out.WriteString("这里还没有条目。\n")
	} else {
		out.WriteString("已到最后一页。\n")
	}
	writeWebMarkdown(w, r, out.String())
}

func serveWebEntryMarkdown(mux *http.ServeMux, w http.ResponseWriter, r *http.Request, ref string) {
	query := cloneValues(r.URL.Query())
	query.Set("ref", ref)
	response := dispatchWebAPI(mux, r, "/api/entry", query)
	if response.Code < 200 || response.Code >= 300 {
		copyWebAPIResponse(w, response, r)
		return
	}
	var entry webEntry
	if err := json.Unmarshal(response.Body.Bytes(), &entry); err != nil {
		http.Error(w, "invalid entry response", http.StatusInternalServerError)
		return
	}
	writeWebMarkdown(w, r, webEntryMarkdown(entry, r, true))
}

func dispatchWebAPI(mux *http.ServeMux, original *http.Request, path string, query url.Values) *httptest.ResponseRecorder {
	request := original.Clone(original.Context())
	request.URL = new(url.URL)
	*request.URL = *original.URL
	request.URL.Path = path
	request.URL.RawPath = ""
	request.URL.RawQuery = query.Encode()
	request.RequestURI = request.URL.RequestURI()
	request.Method = http.MethodGet
	request.Body = http.NoBody
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)
	return response
}

func copyWebAPIResponse(w http.ResponseWriter, response *httptest.ResponseRecorder, r *http.Request) {
	for key, values := range response.Header() {
		for _, value := range values {
			w.Header().Add(key, value)
		}
	}
	w.WriteHeader(response.Code)
	if r.Method != http.MethodHead {
		_, _ = w.Write(response.Body.Bytes())
	}
}

func writeWebMarkdown(w http.ResponseWriter, r *http.Request, body string) {
	w.Header().Set("Content-Type", webMarkdownType)
	w.Header().Set("Content-Disposition", "inline")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Method != http.MethodHead {
		_, _ = w.Write([]byte(body))
	}
}

func webEntryMarkdown(entry webEntry, r *http.Request, whole bool) string {
	var out strings.Builder
	if whole {
		out.WriteString("---\n")
		fmt.Fprintf(&out, "类型: %s\n", entry.Type)
		if entry.Published != "" {
			fmt.Fprintf(&out, "时间: %q\n", webMarkdownTime(entry.Published))
		}
		if entry.Actor != "" {
			fmt.Fprintf(&out, "作者: %q\n", entry.Actor)
		}
		if entry.URL != "" {
			fmt.Fprintf(&out, "原文: %q\n", entry.URL)
		}
		out.WriteString("---\n\n")
		if entry.Post != nil && entry.Post.Title != "" {
			fmt.Fprintf(&out, "# %s\n\n", entry.Post.Title)
		}
	} else {
		date := webMarkdownTime(entry.Published)
		if len(date) >= 10 {
			date = date[:10]
		}
		preview := ""
		if entry.Post != nil {
			preview = entry.Post.Title
			if preview == "" {
				preview = entry.Post.Content
			}
		}
		fmt.Fprintf(&out, "[%s] %s %s %s\n\n", entry.Ref, date, entry.Actor, preview)
	}
	if entry.Type == "Chat" {
		if whole {
			for _, reply := range entry.Replies {
				if reply.Kind == "event" {
					continue
				}
				fmt.Fprintf(&out, "**%s** · %s\n\n%s\n\n", reply.Author, webMarkdownTime(reply.Published), reply.Content)
			}
		}
		return out.String()
	}
	if entry.Post != nil && (whole || entry.Post.Title != "") && strings.TrimSpace(entry.Post.Content) != "" {
		out.WriteString(strings.TrimSpace(entry.Post.Content) + "\n\n")
	}
	for _, post := range []*webPost{entry.Quote, entry.ReplyTo} {
		if post == nil {
			continue
		}
		out.WriteString("> " + strings.TrimSpace(post.Content) + "\n\n")
	}
	if len(entry.Replies) > 0 {
		fmt.Fprintf(&out, "## 评论（%d）\n\n", len(entry.Replies))
		for _, reply := range entry.Replies {
			fmt.Fprintf(&out, "- %s %s\n\n", reply.Author, strings.TrimSpace(reply.Content))
		}
	}
	_ = r
	return out.String()
}

func webMarkdownTime(value string) string {
	t, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return value
	}
	return t.In(time.FixedZone("Asia/Shanghai", 8*60*60)).Format("2006-01-02 15:04")
}

func webMarkdownBase(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

func cloneValues(values url.Values) url.Values {
	result := make(url.Values, len(values))
	for key, values := range values {
		result[key] = append([]string(nil), values...)
	}
	return result
}
