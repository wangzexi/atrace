package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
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
	// A conversation reads as a transcript. A visitor has no conversation API, so a published one
	// falls through to the entry below.
	if id, ok := strings.CutPrefix(ref, "c"); ok && strings.Trim(id, "0123456789") == "" && id != "" {
		response := dispatchWebAPI(mux, r, "/api/conversations/"+id, cloneValues(r.URL.Query()))
		var detail webConversation
		if response.Code == http.StatusOK && json.Unmarshal(response.Body.Bytes(), &detail) == nil {
			writeWebMarkdown(w, r, webConversationMarkdown(detail))
			return
		}
	}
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

type webConversation struct {
	Container struct {
		Source   string `json:"source"`
		NativeID string `json:"nativeId"`
		Kind     string `json:"kind"`
		Title    string `json:"title"`
		Meta     struct {
			Platform string `json:"platform"`
			Device   string `json:"device"`
			Cwd      string `json:"cwd"`
		} `json:"meta"`
		Count     int    `json:"messageCount"`
		CreatedAt string `json:"createdAt"`
		UpdatedAt string `json:"updatedAt"`
	} `json:"container"`
	Turns []struct {
		ActorName string   `json:"actorName"`
		IsSelf    bool     `json:"isSelf"`
		TS        string   `json:"ts"`
		Kind      string   `json:"kind"`
		Text      string   `json:"text"`
		Tools     []string `json:"tools"`
	} `json:"turns"`
	ChatSelf string `json:"chatSelf"`
	ChatPeer string `json:"chatPeer"`
}

// webPlatformName is how a platform the source names is written.
func webPlatformName(platform string) string {
	switch strings.ToLower(platform) {
	case "codex":
		return "Codex"
	case "pi":
		return "Pi"
	}
	return platform
}

var webBlankRun = regexp.MustCompile(`\n[ \t]*(?:\n[ \t]*){2,}`)

// webUser wraps the owner's words in a <user> tag: the boundary is explicit for a model that reads
// it, there is no mark on every line, and the text inside still reads as Markdown. A closing tag
// inside the words is broken so it cannot end the block early.
func webUser(text string) string {
	text = strings.ReplaceAll(text, "</user>", "<\\/user>")
	return "<user>\n" + text + "\n</user>"
}

// webMachineContext reports whether a turn is the runtime's own envelope, not something said.
func webMachineContext(text string) bool {
	text = strings.TrimSpace(text)
	for _, tag := range []string{"environment_context", "permissions instructions", "user_instructions", "system-reminder"} {
		if strings.HasPrefix(text, "<"+tag+">") && strings.HasSuffix(text, "</"+tag+">") {
			return true
		}
	}
	return strings.HasPrefix(text, "The following is the Codex agent history whose")
}

// webBlockStart is a first line that would not stay a line of its own after a speaker's name.
var webBlockStart = regexp.MustCompile("^(?:#{1,6} |[-*+] |\\d+[.)] |>|```|\\||---)")

// webConversationMarkdown writes a conversation as a transcript, as light as it can be: facts in
// the front matter, then who said what, "**Name**：" before the words and no more. The time is
// said once for a stretch of talk, after a pause of ten minutes or on a new day, as in a chat app.
// Runs of tool calls fold into one line and the runtime's own envelopes are left out.
func webConversationMarkdown(c webConversation) string {
	platform, device, cwd := webPlatformName(c.Container.Meta.Platform), c.Container.Meta.Device, c.Container.Meta.Cwd
	self := c.ChatSelf
	if self == "" {
		self = "我"
	}
	peer := platform
	if c.Container.Kind != "ai" && c.ChatPeer != "" {
		peer = c.ChatPeer
	}
	type line struct {
		at         time.Time
		name, body string
	}
	var lines []line
	title := c.Container.Title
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
	for _, t := range c.Turns {
		if webMachineContext(t.Text) {
			continue
		}
		at, _ := time.Parse(time.RFC3339, t.TS)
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
		text := strings.TrimSpace(webBlankRun.ReplaceAllString(t.Text, "\n\n"))
		if text == "" {
			continue
		}
		flush()
		// With an AI there are two sides: the owner's words are tagged and the AI's stand plain, so
		// no one is named, and the front matter says who the AI is. Other talk names everyone.
		name := peer
		if c.Container.Kind == "ai" {
			name = ""
		}
		if t.IsSelf {
			name = self
			if c.Container.Kind == "ai" {
				name = ""
				text = webUser(text)
			}
		} else if c.Container.Kind != "ai" && t.ActorName != "" {
			name = t.ActorName
		}
		lines = append(lines, line{at: at, name: name, body: text})
	}
	flush()
	var out strings.Builder
	out.WriteString("---\n类型: 对话\n")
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
	fmt.Fprintf(&out, "开始: %q\n更新: %q\n消息: %d\n", webMarkdownTime(c.Container.CreatedAt), webMarkdownTime(c.Container.UpdatedAt), c.Container.Count)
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
		if l.name == "" {
			out.WriteString(l.body + "\n\n")
			continue
		}
		first, _, _ := strings.Cut(l.body, "\n")
		if webBlockStart.MatchString(first) {
			fmt.Fprintf(&out, "**%s**：\n\n%s\n\n", l.name, l.body)
		} else {
			fmt.Fprintf(&out, "**%s**：%s\n\n", l.name, l.body)
		}
	}
	return out.String()
}
