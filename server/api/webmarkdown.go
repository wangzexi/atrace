package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strconv"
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
		// A page asked for as Markdown (Accept: text/markdown) answers with its Markdown at the same address.
		if r.URL.Path == "/" || webPagePath.MatchString(r.URL.Path) {
			w.Header().Add("Vary", "Accept")
			if prefersMarkdown(r.Header.Get("Accept")) {
				if r.URL.Path == "/" {
					serveWebTimelineMarkdown(mux, w, r)
				} else {
					serveWebEntryMarkdown(mux, w, r, strings.TrimPrefix(r.URL.Path, "/"))
				}
				return true
			}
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

var webPagePath = regexp.MustCompile(`^/[A-Za-z0-9][A-Za-z0-9-]{0,38}[A-Za-z0-9]$`)

// prefersMarkdown says whether an Accept header asks for Markdown rather than the page: text/markdown is
// accepted, and not less wanted than text/html. A browser does not name text/markdown, so it gets the page.
func prefersMarkdown(accept string) bool {
	quality := func(media string) float64 {
		best := -1.0
		for _, part := range strings.Split(accept, ",") {
			fields := strings.Split(strings.TrimSpace(part), ";")
			if strings.TrimSpace(strings.ToLower(fields[0])) != media {
				continue
			}
			q := 1.0
			for _, f := range fields[1:] {
				if v, ok := strings.CutPrefix(strings.TrimSpace(f), "q="); ok {
					if parsed, err := strconv.ParseFloat(v, 64); err == nil {
						q = parsed
					}
				}
			}
			best = max(best, q)
		}
		return best
	}
	markdown := quality("text/markdown")
	return markdown > 0 && markdown >= quality("text/html")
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
	out.WriteString(webMarkdownGuide(webMarkdownBase(r)))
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
	// A conversation reads as a transcript: it is the same entry, with its messages as the replies.
	if entry.Type == "Session" {
		writeWebMarkdown(w, r, webConversationMarkdown(entry))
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
		ref := entry.PublicRef
		if ref == "" {
			ref = entry.Ref
			if entry.Type == "Session" {
				ref = strings.TrimPrefix(entry.URL, "/")
			}
		}
		fmt.Fprintf(&out, "[%s] %s %s %s\n\n", ref, date, entry.Actor, preview)
	}
	if entry.Type == "Session" {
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
	if whole && entry.Post != nil {
		writeMarkdownMedia(&out, webMarkdownBase(r), entry.Post)
	}
	for i, post := range []*webPost{entry.ReplyTo, entry.Quote} {
		if post == nil {
			continue
		}
		if whole {
			if i == 0 {
				out.WriteString("回复：\n\n")
			} else {
				out.WriteString("引用：\n\n")
			}
			if post.Author != "" || post.URL != "" {
				fmt.Fprintf(&out, "> %s", strings.Join(strings.Fields(post.Author), " "))
				if post.URL != "" {
					fmt.Fprintf(&out, " · [原帖](<%s>)", post.URL)
				}
				out.WriteString("\n>\n")
			}
		}
		for _, line := range strings.Split(strings.TrimSpace(post.Content), "\n") {
			fmt.Fprintf(&out, "> %s\n", line)
		}
		out.WriteByte('\n')
		if whole {
			writeMarkdownMedia(&out, webMarkdownBase(r), post)
		}
	}
	if len(entry.Replies) > 0 {
		fmt.Fprintf(&out, "## 评论（%d）\n\n", len(entry.Replies))
		for _, reply := range entry.Replies {
			fmt.Fprintf(&out, "- %s %s\n\n", reply.Author, strings.TrimSpace(reply.Content))
		}
	}
	return out.String()
}

func writeMarkdownMedia(out *strings.Builder, base string, post *webPost) {
	for _, path := range post.Images {
		fmt.Fprintf(out, "![图片](%s%s)\n\n", base, path)
	}
	for _, path := range post.Videos {
		fmt.Fprintf(out, "[视频](%s%s)\n\n", base, path)
	}
}

func webMarkdownTime(value string) string {
	t, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return value
	}
	return t.In(time.FixedZone("Asia/Shanghai", 8*60*60)).Format("2006-01-02 15:04")
}

// webMarkdownGuide tells a program that reads this page (an AI) how to search and read the archive.
func webMarkdownGuide(base string) string {
	return fmt.Sprintf("> 给读这个页面的程序（AI）：这是只读的 Markdown 版本，不用执行脚本。\n"+
		">\n"+
		"> - 搜索：`%[1]s/index.md?q=关键词`，加 `regex=1` 按正则匹配。\n"+
		"> - 类型：`types=Create,Reply,Announce,Like,Add,Session`，逗号分隔；不写时只有帖子，加 `Session` 才包含会话。\n"+
		"> - 翻页：使用每页末尾的「下一页」链接。\n"+
		"> - 单条：`%[1]s/<标识>.md`，每条前面方括号里的就是标识；帖子带评论，会话是完整会话记录。\n"+
		"> - 请求头 `Accept: text/markdown` 时，页面地址本身也直接返回 Markdown。\n\n", base)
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

var webBlankRun = regexp.MustCompile(`\n[ \t]*(?:\n[ \t]*){2,}`)

// webUser wraps the owner's words in a <user> tag: the boundary is explicit for a model that reads
// it, there is no mark on every line, and the text inside still reads as Markdown. A closing tag
// inside the words is broken so it cannot end the block early.
func webUser(text string) string {
	text = strings.ReplaceAll(text, "</user>", "<\\/user>")
	return "<user>\n" + text + "\n</user>"
}

// webConversationMarkdown tags the owner's messages and names other speakers.
// It shows the time after a pause of ten minutes or on a new day.
func webConversationMarkdown(c webEntry) string {
	var meta struct {
		Platform string `json:"platform"`
		Device   string `json:"device"`
		Cwd      string `json:"cwd"`
	}
	_ = json.Unmarshal(c.Meta, &meta)
	platform, device, cwd := meta.Platform, meta.Device, meta.Cwd
	title := ""
	if c.Post != nil {
		title = c.Post.Title
	}
	type line struct {
		at   time.Time
		body string
	}
	var lines []line
	tools, names := 0, []string{}
	var last time.Time
	flush := func() {
		if tools == 0 {
			return
		}
		note := fmt.Sprintf("*调用了 %d 次工具", tools)
		if len(names) > 0 {
			note += "：" + strings.Join(names, "、")
		}
		lines = append(lines, line{at: last, body: note + "*"})
		tools, names = 0, nil
	}
	for _, t := range c.Replies {
		at, _ := time.Parse(time.RFC3339, t.Published)
		if t.Kind == "event" {
			tools += max(len(t.Tools), 1)
			last = at
			for _, name := range t.Tools {
				if !slices.Contains(names, name) {
					names = append(names, name)
				}
			}
			continue
		}
		// Runs of blank lines (pasted from elsewhere) are one blank line.
		text := strings.TrimSpace(webBlankRun.ReplaceAllString(t.Content, "\n\n"))
		if text == "" {
			continue
		}
		flush()
		if t.IsSelf {
			text = webUser(text)
		} else if t.Author != "" {
			text = strings.Join(strings.Fields(t.Author), " ") + "：\n\n" + text
		}
		lines = append(lines, line{at: at, body: text})
	}
	flush()
	var out strings.Builder
	out.WriteString("---\n类型: 会话\n")
	fmt.Fprintf(&out, "平台: %s\n", platform)
	// Where it ran, as scp writes it: device:directory. A device alone says where when no directory is known.
	switch {
	case device != "" && cwd != "":
		fmt.Fprintf(&out, "位置: %s:%s\n", device, cwd)
	case device != "":
		fmt.Fprintf(&out, "位置: %s\n", device)
	case cwd != "":
		fmt.Fprintf(&out, "位置: %s\n", cwd)
	}
	fmt.Fprintf(&out, "开始: %q\n更新: %q\n消息: %d\n", webMarkdownTime(c.CreatedAt), webMarkdownTime(c.UpdatedAt), c.MessageCount)
	out.WriteString("---\n\n")
	if title == "" {
		title = platform
	}
	fmt.Fprintf(&out, "# %s\n\n", strings.ReplaceAll(title, "\n", " "))
	zone := time.FixedZone("Asia/Shanghai", 8*60*60)
	var before time.Time
	for i, l := range lines {
		// The conversation's own start is in the front matter, so the first stretch has no time.
		if i > 0 && (l.at.Sub(before) > 10*time.Minute || l.at.In(zone).Format("2006-01-02") != before.In(zone).Format("2006-01-02")) {
			fmt.Fprintf(&out, "*%s*\n\n", l.at.In(zone).Format("2006-01-02 15:04"))
		}
		before = l.at
		out.WriteString(l.body + "\n\n")
	}
	return out.String()
}
