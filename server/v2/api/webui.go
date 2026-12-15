package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/wangzexi/atrace/server/v2/publish"
	"github.com/wangzexi/atrace/server/v2/store"
)

type webPost struct {
	InReplyTo string   `json:"inReplyTo,omitempty"`
	ID        string   `json:"id"`
	Author    string   `json:"author"`
	AuthorID  string   `json:"authorId,omitempty"`
	Title     string   `json:"title"`
	Content   string   `json:"content"`
	Published string   `json:"published"`
	URL       string   `json:"url"`
	Images    []string `json:"images"`
	Videos    []string `json:"videos"`
}
type webReply struct {
	Ref        string   `json:"ref,omitempty"`
	Gone       bool     `json:"gone,omitempty"`
	Public     bool     `json:"public,omitempty"`
	ActivityID int64    `json:"activityId,omitempty"`
	ReplyTo    string   `json:"replyTo,omitempty"`
	Kind       string   `json:"kind,omitempty"`
	IsSelf     bool     `json:"isSelf,omitempty"`
	Tools      []string `json:"tools,omitempty"`
	Author     string   `json:"author"`
	AuthorID   string   `json:"authorId,omitempty"`
	Published  string   `json:"published"`
	Content    string   `json:"content"`
}
type webEntry struct {
	ChatSelf     string     `json:"chatSelf,omitempty"`
	ChatPeer     string     `json:"chatPeer,omitempty"`
	MessageCount int        `json:"messageCount,omitempty"`
	ChatKind     string     `json:"chatKind,omitempty"`
	ActivityID   int64      `json:"activityId"`
	Ref          string     `json:"ref"`
	Gone         bool       `json:"gone"`
	Dropped      bool       `json:"dropped"`
	Public       bool       `json:"public"`
	Alias        string     `json:"alias"`
	ID           string     `json:"id"`
	Type         string     `json:"type"`
	Source       string     `json:"source"`
	Actor        string     `json:"actor"`
	ActorID      string     `json:"actorId,omitempty"`
	URL          string     `json:"url"`
	Published    string     `json:"published"`
	Observed     string     `json:"observed"`
	Post         *webPost   `json:"post"`
	Quote        *webPost   `json:"quote"`
	ReplyTo      *webPost   `json:"replyTo"`
	Replies      []webReply `json:"replies"`
}

func webFeedPost(e *store.Entry, name, account string) *webPost {
	p := &webPost{ID: e.Source + ":" + e.NativeID, Author: name, AuthorID: account, Content: e.Text, Published: webTime(e.TS)}
	if e.Attrs != nil {
		var a struct{ Name, URL string }
		_ = json.Unmarshal([]byte(*e.Attrs), &a)
		p.Title = a.Name
		if strings.HasPrefix(a.URL, "https://") || strings.HasPrefix(a.URL, "http://") {
			p.URL = a.URL
		}
	}
	return p
}

func webTools(t store.Entry) []string {
	var attrs struct {
		Tools []string `json:"tools"`
	}
	if t.Attrs != nil {
		_ = json.Unmarshal([]byte(*t.Attrs), &attrs)
	}
	if attrs.Tools == nil {
		return []string{}
	}
	return attrs.Tools
}

func webTime(ms int64) string { return time.UnixMilli(ms).UTC().Format(time.RFC3339) }
func webRef(typ string, id int64) string {
	if typ == "container" {
		return fmt.Sprintf("c%02d", id)
	}
	return fmt.Sprintf("e%02d", id)
}
func publicEntry(p store.WebPublic) webEntry {
	id, typ := p.EntryID, "entry"
	if p.ContainerID != 0 {
		id, typ = p.ContainerID, "container"
	}
	ref := webRef(typ, id)
	x := webEntry{Ref: ref, ID: ref, Type: "Create", Public: true, Alias: p.Alias, Published: webTime(p.PublishedAt), Observed: webTime(p.PublishedAt), Post: &webPost{ID: ref, Title: p.Snapshot.Title, Published: webTime(p.PublishedAt)}}
	for i, e := range p.Snapshot.Entries {
		if i == 0 {
			x.Source = e.Source
			x.Published = webTime(e.TS)
			x.Post.Published = x.Published
			x.Post.Content = e.Text
			if typ == "entry" {
				x.Type = map[string]string{"post": "Create", "comment": "Create", "repost": "Announce", "like": "Like", "bookmark": "Add"}[e.Kind]
			}
			for _, b := range e.Blobs {
				if b.Kind == "image" {
					x.Post.Images = append(x.Post.Images, "/files/"+b.SHA256)
				}
				if b.Kind == "video" {
					x.Post.Videos = append(x.Post.Videos, "/files/"+b.SHA256)
				}
			}
		} else {
			x.Replies = append(x.Replies, webReply{Published: webTime(e.TS), Content: e.Text})
		}
	}
	return x
}

type SiteConfig struct {
	File   string
	Title  string
	Footer string
}

func RegisterWebUI(mux *http.ServeMux, st *store.Store, webBuildDir, publicOutDir string, noAuth bool, site SiteConfig) {
	if site.Title == "" {
		site.Title = "Atrace"
	}
	if webBuildDir == "" {
		webBuildDir = "../client/web/build"
	}
	owner := func(r *http.Request) bool {
		if noAuth {
			return true
		}
		v := strings.Fields(r.Header.Get("Authorization"))
		token := ""
		if len(v) == 2 && strings.EqualFold(v[0], "Bearer") {
			token = v[1]
		} else if cookie, err := r.Cookie("atrace_v2_session"); err == nil {
			token = cookie.Value
		}
		if token == "" {
			return false
		}
		scope, e := st.AuthToken(token)
		return e == nil && scope == "admin"
	}
	respond := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	mux.HandleFunc("POST /login", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 8192)
		if err := r.ParseForm(); err != nil {
			http.Error(w, "invalid login", 400)
			return
		}
		token := r.PostForm.Get("password")
		scope, err := st.AuthToken(token)
		if err != nil || scope != "admin" {
			http.Error(w, "invalid credentials", 401)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "atrace_v2_session", Value: token, Path: "/", HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteStrictMode})
		w.WriteHeader(204)
	})
	mux.HandleFunc("POST /logout", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "atrace_v2_session", Path: "/", MaxAge: -1, HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteStrictMode})
		w.WriteHeader(204)
	})
	registerWebSettings(mux, site, owner)
	mux.HandleFunc("GET /api/events", func(w http.ResponseWriter, r *http.Request) {
		f, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "stream unavailable", 500)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		fmt.Fprint(w, ": connected\n\n")
		f.Flush()
		version := st.Revision()
		changes := time.NewTicker(2 * time.Second)
		defer changes.Stop()
		t := time.NewTicker(20 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-r.Context().Done():
				return
			case <-changes.C:
				if next := st.Revision(); next != version {
					version = next
					if owner(r) {
						fmt.Fprint(w, "event: entries\ndata: {}\n\n")
						f.Flush()
					}
				}
			case <-t.C:
				fmt.Fprint(w, ": keepalive\n\n")
				f.Flush()
			}
		}
	})
	mux.HandleFunc("GET /files/{hash}", func(w http.ResponseWriter, r *http.Request) {
		h := r.PathValue("hash")
		if !owner(r) {
			pubs, err := st.WebPublications(r.Context())
			if err != nil {
				http.Error(w, err.Error(), 500)
				return
			}
			allowed := false
			for _, p := range pubs {
				for _, entry := range p.Snapshot.Entries {
					for _, b := range entry.Blobs {
						if b.SHA256 == h {
							allowed = true
						}
					}
				}
			}
			if !allowed {
				http.NotFound(w, r)
				return
			}
		}

		mime, ok := st.CanReadBlob(r.Context(), "admin", h)
		if !ok {
			http.NotFound(w, r)
			return
		}
		f, e := st.OpenBlob(h)
		if e != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		w.Header().Set("Content-Type", mime)
		_, _ = io.Copy(w, f)
	})
	build := func(r *http.Request, item store.BrowserItem) (webEntry, int64, error) {
		ctx := r.Context()
		x := webEntry{Type: "Create", Published: webTime(item.TS), Observed: webTime(item.TS), Replies: nil}
		var id int64
		var typ string
		var person int64
		if item.Entry != nil {
			e := item.Entry
			id = e.ID
			typ = "entry"
			name, account, _, pid, err := st.WebActor(ctx, e.ActorID)
			if err != nil {
				return x, 0, err
			}
			person = pid
			x.Source = e.Source
			x.ActivityID = id
			x.ID = e.Source + ":" + e.NativeID
			x.Actor = name
			x.ActorID = account
			x.Published = webTime(e.TS)
			x.Observed = webTime(e.ObservedAt)
			x.Gone = e.State == "gone"
			x.Dropped = e.State == "undone"
			x.Type = map[string]string{"post": "Create", "comment": "Create", "repost": "Announce", "like": "Like", "bookmark": "Add"}[e.Kind]
			p := webFeedPost(e, name, account)
			x.URL = p.URL
			for _, b := range item.Blobs {
				if b.Kind == "image" {
					p.Images = append(p.Images, "/files/"+b.SHA256)
				}
				if b.Kind == "video" {
					p.Videos = append(p.Videos, "/files/"+b.SHA256)
				}
			}
			x.Post = p
			if e.RefNativeID != nil {
				target, err := st.WebTarget(ctx, e)
				if err != nil {
					return x, 0, err
				}
				var quote *webPost
				if target != nil {
					author, aid, _, _, err := st.WebActor(ctx, target.ActorID)
					if err != nil {
						return x, 0, err
					}
					quote = webFeedPost(target, author, aid)
				}
				if e.Kind == "comment" {
					p.InReplyTo = *e.RefNativeID
					x.ReplyTo = quote
				} else {
					x.Quote = quote
					if quote != nil && x.URL == "" && (e.Kind == "like" || e.Kind == "bookmark") {
						x.URL = quote.URL
					}
					if e.Text == "" && e.Kind != "post" {
						x.Post = nil
					}
				}
			}
			if r.URL.Path == "/api/entry" && (e.Kind == "post" || e.Kind == "comment") {
				comments, err := st.WebComments(ctx, e)
				if err != nil {
					return x, 0, err
				}
				names := map[string]string{}
				for _, reply := range comments {
					author, aid, self, _, err := st.WebActor(ctx, reply.ActorID)
					if err != nil {
						return x, 0, err
					}
					names[reply.NativeID] = author
					v := webReply{Author: author, AuthorID: aid, Content: reply.Text, Published: webTime(reply.TS), Ref: webRef("entry", reply.ID), Gone: reply.State == "gone"}
					if self {
						pub, _, err := st.WebPublication(ctx, "entry", reply.ID)
						if err != nil {
							return x, 0, err
						}
						v.ActivityID = reply.ID
						v.Public = pub != ""
					}
					x.Replies = append(x.Replies, v)
				}
				for i, reply := range comments {
					x.Replies[i].ReplyTo = names[value(reply.RefNativeID)]
				}
			}
		} else {
			c := item.Container
			x.Source = c.Source
			id = c.ID
			typ = "container"
			x.ID = c.NativeID
			x.Actor = c.Source
			title := c.Title
			if title == "" {
				title = c.Source
			}
			x.Post = &webPost{ID: c.NativeID, Author: c.Source, Title: title, Published: x.Published}
			turns, err := st.ReadContainerEntries(ctx, "admin", c.ID, false)
			if err != nil {
				return x, 0, err
			}
			for i, t := range turns {
				name, account, _, _, e := st.WebActor(ctx, t.ActorID)
				if e != nil {
					return x, 0, e
				}
				if i == 0 {
					x.Post.Content = t.Text
					x.Actor = name
					x.ActorID = account
					x.Post.Author = name
					x.Post.AuthorID = account
					x.Observed = webTime(t.ObservedAt)
				} else {
					x.Replies = append(x.Replies, webReply{Author: name, AuthorID: account, Published: webTime(t.TS), Content: t.Text})
				}
			}
		}
		ref, alias, err := st.WebPublication(ctx, typ, id)
		if err != nil {
			return x, 0, err
		}
		x.Ref = webRef(typ, id)
		if ref != "" {
			x.Public = true
		}
		x.Alias = alias
		return x, person, nil
	}

	buildSlice := func(r *http.Request, item store.BrowserItem, full bool) (webEntry, error) {
		c := item.Container
		ref := fmt.Sprintf("d%d-%s", c.ID, strings.ReplaceAll(item.Day, "-", ""))
		count, latest, latestAt, err := st.WebDaySummary(r.Context(), c.ID, item.Day)
		if err != nil {
			return webEntry{}, err
		}
		if count == 0 {
			return webEntry{}, fmt.Errorf("empty slice")
		}
		url := fmt.Sprintf("/c%d", c.ID)
		x := webEntry{Ref: ref, ID: ref, Type: "Chat", Source: c.Source, ChatKind: c.Kind, MessageCount: count, Actor: c.Source, Published: webTime(latestAt), Observed: webTime(item.TS), URL: url,
			Post: &webPost{ID: ref, Author: c.Source, Title: c.Title, Content: latest, Published: webTime(latestAt), URL: url}}
		x.ChatSelf, x.ChatPeer, err = st.WebChatNames(r.Context(), c.ID)
		if err != nil {
			return x, err
		}
		if c.Kind == "group" || c.Kind == "topic" {
			x.ChatPeer = c.Title
		}
		// The timeline shows the title and the latest word; only the whole day reads every turn.
		if full {
			turns, err := st.WebDayEntries(r.Context(), c.ID, item.Day, -1)
			if err != nil {
				return x, err
			}
			for _, t := range turns {
				name, account, self, _, e := st.WebActor(r.Context(), t.ActorID)
				if e != nil {
					return x, e
				}
				x.Replies = append(x.Replies, webReply{Author: name, AuthorID: account, Published: webTime(t.TS), Content: t.Text, IsSelf: self, Kind: t.Kind, Tools: webTools(t)})
			}
		}
		pub, alias, e := st.WebPublication(r.Context(), "container", c.ID)
		x.Public = pub != ""
		x.Alias = alias
		return x, e
	}
	summary := func(r *http.Request, item store.BrowserItem) (map[string]any, error) {
		c := item.Container
		preview, e := st.WebPreview(r.Context(), c.ID)
		if e != nil {
			return nil, e
		}
		pub, alias, e := st.WebPublication(r.Context(), "container", c.ID)
		if e != nil {
			return nil, e
		}
		return map[string]any{"id": c.ID, "source": c.Source, "nativeId": c.NativeID, "kind": c.Kind, "title": c.Title, "meta": json.RawMessage(item.Meta), "messageCount": item.MessageCount, "createdAt": webTime(c.CreatedAt), "updatedAt": webTime(c.UpdatedAt), "public": pub != "", "ref": pub, "alias": alias, "preview": preview}, nil
	}
	mux.HandleFunc("GET /api/conversations", func(w http.ResponseWriter, r *http.Request) {
		if !owner(r) {
			http.Error(w, "unauthorized", 401)
			return
		}
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		items, e := st.WebConversations(r.Context(), r.URL.Query().Get("source"), r.URL.Query().Get("q"), limit)
		if e != nil {
			http.Error(w, e.Error(), 500)
			return
		}
		out := []map[string]any{}
		for _, item := range items {
			x, err := summary(r, item)
			if err != nil {
				http.Error(w, err.Error(), 500)
				return
			}
			out = append(out, x)
		}
		respond(w, out)
	})
	openConversation := func(r *http.Request, id int64) (store.BrowserItem, error) {
		item, err := st.WebConversation(r.Context(), id)
		if err == nil && refreshItem(r, st, item) {
			return st.WebConversation(r.Context(), id)
		}
		return item, err
	}
	mux.HandleFunc("GET /api/conversations/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !owner(r) {
			http.Error(w, "unauthorized", 401)
			return
		}
		id, e := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if e != nil || id < 1 {
			http.NotFound(w, r)
			return
		}
		item, e := openConversation(r, id)
		if e != nil {
			http.NotFound(w, r)
			return
		}
		c, e := summary(r, item)
		if e != nil {
			http.Error(w, e.Error(), 500)
			return
		}
		active, e := st.ReadContainerEntries(r.Context(), "admin", id, false)
		if e != nil {
			http.Error(w, e.Error(), 500)
			return
		}
		all, e := st.ReadContainerEntries(r.Context(), "admin", id, true)
		if e != nil {
			http.Error(w, e.Error(), 500)
			return
		}
		turns := active
		if r.URL.Query().Get("branches") == "true" {
			turns = all
		}
		out := []map[string]any{}
		for _, t := range turns {
			name, _, self, _, err := st.WebActor(r.Context(), t.ActorID)
			if err != nil {
				http.Error(w, err.Error(), 500)
				return
			}
			out = append(out, map[string]any{"actorName": name, "isSelf": self, "ts": webTime(t.TS), "kind": t.Kind, "text": t.Text, "tools": webTools(t)})
		}
		self, peer, e := st.WebChatNames(r.Context(), id)
		if e != nil {
			http.Error(w, e.Error(), 500)
			return
		}
		respond(w, map[string]any{"container": c, "turns": out, "hasMultipleBranches": len(all) > len(active), "chatSelf": self, "chatPeer": peer})
	})
	list := func(r *http.Request) ([]webEntry, error) {
		if !owner(r) {
			pubs, err := st.WebPublications(r.Context())
			if err != nil {
				return nil, err
			}
			result := []webEntry{}
			q := r.URL.Query()
			if q.Get("visibility") == "private" {
				return result, nil
			}
			var re *regexp.Regexp
			if q.Get("regex") == "1" && q.Get("q") != "" {
				re, err = regexp.Compile(q.Get("q"))
				if err != nil {
					return nil, err
				}
			}
			for _, p := range pubs {
				x := publicEntry(p)
				if kinds := q.Get("types"); kinds != "" && !strings.Contains(","+kinds+",", ","+x.Type+",") {
					continue
				}
				text := x.Post.Title + " " + x.Post.Content
				for _, v := range x.Replies {
					text += " " + v.Content
				}
				if query := q.Get("q"); query != "" {
					if re != nil && !re.MatchString(text) || re == nil && !strings.Contains(strings.ToLower(text), strings.ToLower(query)) {
						continue
					}
				}
				result = append(result, x)
			}
			return result, nil
		}
		q := r.URL.Query()
		var re *regexp.Regexp
		var e error
		if q.Get("regex") == "1" && q.Get("q") != "" {
			re, e = regexp.Compile(q.Get("q"))
			if e != nil {
				return nil, e
			}
		}
		after := q.Get("after")
		seenAfter := after == ""
		typesFilter := q.Get("types")
		visFilter := q.Get("visibility")
		person, _ := strconv.ParseInt(q.Get("person"), 10, 64)
		filter := store.WebFilter{Types: typesFilter, Query: q.Get("q"), Regex: re, Person: person, Visibility: visFilter}
		out := []webEntry{}
		for offset := 0; ; offset += 50 {
			chunk, err := st.WebTimeline(r.Context(), 50, offset, filter)
			if err != nil {
				return nil, err
			}
			for _, item := range chunk {
				var x webEntry
				if item.Type == "slice" {
					x, err = buildSlice(r, item, false)
				} else {
					x, _, err = build(r, item)
				}
				if err != nil {
					return nil, err
				}
				if !seenAfter {
					if x.Ref == after {
						seenAfter = true
					}
					continue
				}
				out = append(out, x)
				if len(out) >= 31 {
					return out, nil
				}
			}
			if len(chunk) < 50 {
				break
			}
		}
		return out, nil
	}
	mux.HandleFunc("GET /api/entries", func(w http.ResponseWriter, r *http.Request) {
		v, e := list(r)
		if e != nil {
			http.Error(w, e.Error(), 400)
			return
		}
		start := 0
		if !owner(r) {
			if after := r.URL.Query().Get("after"); after != "" {
				for i, x := range v {
					if x.Ref == after {
						start = i + 1
						break
					}
				}
			}
		}
		end := start + 30
		if end > len(v) {
			end = len(v)
		}
		next := ""
		if end < len(v) && end > start {
			next = v[end-1].Ref
		}
		respond(w, map[string]any{"entries": v[start:end], "next": next, "more": end < len(v), "owner": owner(r)})
	})
	mux.HandleFunc("GET /api/entry", func(w http.ResponseWriter, r *http.Request) {
		if !owner(r) {
			pubs, err := st.WebPublications(r.Context())
			if err != nil {
				http.Error(w, err.Error(), 500)
				return
			}
			ref := r.URL.Query().Get("ref")
			for _, p := range pubs {
				x := publicEntry(p)
				if ref == x.Ref || ref == p.Ref || ref == p.Alias && p.Alias != "" {
					respond(w, x)
					return
				}
			}
			http.NotFound(w, r)
			return
		}
		ref := r.URL.Query().Get("ref")
		if m := regexp.MustCompile(`^d([1-9][0-9]*)-([0-9]{8})$`).FindStringSubmatch(ref); m != nil {
			id, err := strconv.ParseInt(m[1], 10, 64)
			day := m[2][:4] + "-" + m[2][4:6] + "-" + m[2][6:]
			_, dateErr := time.Parse("2006-01-02", day)
			item, e := st.WebConversation(r.Context(), id)
			if err != nil || dateErr != nil || e != nil {
				http.NotFound(w, r)
				return
			}
			turns, e := st.WebDayEntries(r.Context(), id, day, -1)
			if e == nil && len(turns) > 0 && refreshItem(r, st, item) {
				item, e = st.WebConversation(r.Context(), id)
				if e == nil {
					turns, e = st.WebDayEntries(r.Context(), id, day, -1)
				}
			}
			item.Day = day
			if e != nil || len(turns) == 0 {
				http.NotFound(w, r)
				return
			}
			item.TS = turns[len(turns)-1].TS
			x, e := buildSlice(r, item, true)
			if e != nil {
				http.Error(w, e.Error(), 500)
				return
			}
			respond(w, x)
			return
		}
		typ, id, e := st.WebResolve(r.Context(), ref)
		if e != nil {
			if len(ref) < 3 {
				http.NotFound(w, r)
				return
			}
			id, e = strconv.ParseInt(ref[1:], 10, 64)
			if e != nil {
				http.NotFound(w, r)
				return
			}
			if ref[0] == 'e' {
				typ = "entry"
			} else if ref[0] == 'c' {
				typ = "container"
			} else {
				http.NotFound(w, r)
				return
			}
		}
		if typ == "container" {
			item, err := openConversation(r, id)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			item.TS = item.Container.CreatedAt
			x, _, err := build(r, item)
			if err != nil {
				http.Error(w, err.Error(), 500)
				return
			}
			respond(w, x)
			return
		}
		if id > 0 {
			items, err := st.WebTimeline(r.Context(), 1, 0, store.WebFilter{EntryID: id})
			if err == nil && len(items) > 0 && refreshItem(r, st, items[0]) {
				items, err = st.WebTimeline(r.Context(), 1, 0, store.WebFilter{EntryID: id})
			}
			if err != nil {
				http.Error(w, err.Error(), 500)
				return
			}
			if len(items) > 0 {
				x, _, err := build(r, items[0])
				if err != nil {
					http.Error(w, err.Error(), 500)
					return
				}
				respond(w, x)
				return
			}
		}
		http.NotFound(w, r)
	})
	mux.HandleFunc("/admin/", func(w http.ResponseWriter, r *http.Request) {
		if !owner(r) {
			http.Error(w, "unauthorized", 401)
			return
		}
		ctx := r.Context()
		path := r.URL.Path
		switch {
		case path == "/admin/fetch" && r.Method == "POST":
			respond(w, map[string]bool{"asked": false})
			return
		case path == "/admin/sources" && r.Method == "GET":
			sources, e := st.WebSources(ctx)
			if e != nil {
				http.Error(w, e.Error(), 500)
				return
			}
			online := map[string]bool{}
			for _, name := range st.Refresh.Online() {
				online[name] = true
			}
			out := make([]map[string]any, 0, len(sources))
			for _, x := range sources {
				out = append(out, map[string]any{"name": x.Name, "entries": x.Entries, "lastObserved": webTime(x.LastObserved), "online": online[x.Name]})
			}
			respond(w, map[string]any{"sources": out})
			return
		case path == "/admin/people" && r.Method == "GET":
			p, a, e := st.WebPeople(ctx)
			if e != nil {
				http.Error(w, e.Error(), 500)
				return
			}
			respond(w, map[string]any{"people": p, "offered": a})
			return
		case path == "/admin/people/of" && r.Method == "GET":
			id, e := st.WebPersonOf(ctx, r.URL.Query().Get("account"))
			if e != nil {
				http.Error(w, e.Error(), 500)
				return
			}
			respond(w, map[string]int64{"id": id})
			return
		case path == "/admin/people/order" && r.Method == "PUT":
			var req struct {
				People []int64 `json:"people"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
			if err := st.WebOrderPeople(ctx, req.People); err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
			w.WriteHeader(204)
			return
		case path == "/admin/people" && r.Method == "POST" || strings.HasPrefix(path, "/admin/people/") && (r.Method == "PUT" || r.Method == "DELETE"):
			var id int64
			var e error
			if path != "/admin/people" {
				id, e = strconv.ParseInt(strings.TrimPrefix(path, "/admin/people/"), 10, 64)
				if e != nil || id < 1 {
					http.Error(w, "invalid id", 400)
					return
				}
			}
			if r.Method == "DELETE" {
				e = st.WebDeletePerson(ctx, id)
			} else {
				var req struct {
					Name     string   `json:"name"`
					Accounts []string `json:"accounts"`
				}
				if e = json.NewDecoder(r.Body).Decode(&req); e == nil {
					id, e = st.WebSavePerson(ctx, id, req.Name, req.Accounts)
				}
			}
			if e != nil {
				http.Error(w, e.Error(), 400)
				return
			}
			if r.Method == "POST" {
				respond(w, map[string]int64{"id": id})
			} else {
				w.WriteHeader(204)
			}
			return
		case strings.HasPrefix(path, "/admin/entry/") && r.Method == "PATCH":
			ref := strings.TrimPrefix(path, "/admin/entry/")
			typ, id, e := st.WebResolve(ctx, ref)
			if e != nil && len(ref) >= 2 {
				id, e = strconv.ParseInt(ref[1:], 10, 64)
				if ref[0] == 'e' {
					typ = "entry"
				} else if ref[0] == 'c' {
					typ = "container"
				} else {
					e = fmt.Errorf("invalid ref")
				}
			}
			if e != nil || id < 1 {
				http.NotFound(w, r)
				return
			}
			var req struct {
				Hidden *bool   `json:"hidden"`
				Public *bool   `json:"public"`
				Alias  *string `json:"alias"`
			}
			if e = json.NewDecoder(r.Body).Decode(&req); e != nil {
				http.Error(w, e.Error(), 400)
				return
			}
			pub, alias, e := st.WebPublication(ctx, typ, id)
			if e == nil && req.Hidden != nil {
				if typ != "entry" || req.Public != nil || req.Alias != nil {
					http.Error(w, "invalid hide operation", 400)
					return
				}
				e = st.WebSetHidden(ctx, id, *req.Hidden)
			}
			if e == nil && req.Public != nil {
				if *req.Public && pub == "" {
					var p store.Publication
					if typ == "entry" {
						p, e = st.PublishEntry(ctx, id, alias)
					} else {
						p, e = st.PublishContainer(ctx, id, alias)
					}
					pub = p.Ref
				} else if !*req.Public && pub != "" {
					e = st.Unpublish(ctx, pub)
					pub = ""
				}
			}
			if e == nil && req.Alias != nil {
				if pub == "" {
					e = fmt.Errorf("entry is private")
				} else if *req.Alias != "" && (!regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,38}[a-z0-9]$`).MatchString(*req.Alias) || regexp.MustCompile(`^[a-z0-9]{8}$`).MatchString(*req.Alias) || *req.Alias == "login" || *req.Alias == "settings") {
					e = fmt.Errorf("invalid alias")
				} else {
					e = st.WebAlias(ctx, pub, *req.Alias)
				}
			}
			if e == nil && publicOutDir != "" {
				e = publish.ExportStatic(ctx, st, publicOutDir)
			}
			if e != nil {
				http.Error(w, e.Error(), 400)
				return
			}
			w.WriteHeader(204)
			return
		}
		http.NotFound(w, r)
	})
	markdown := registerWebMarkdown(mux)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if markdown(w, r) {
			return
		}
		if r.Method != "GET" && r.Method != "HEAD" {
			http.NotFound(w, r)
			return
		}
		clean := filepath.Clean("/" + r.URL.Path)
		path := filepath.Join(webBuildDir, clean)
		if info, e := os.Stat(path); e == nil && !info.IsDir() {
			http.ServeFile(w, r, path)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/assets/") {
			http.NotFound(w, r)
			return
		}
		http.ServeFile(w, r, filepath.Join(webBuildDir, "index.html"))
	})
}
func value(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
