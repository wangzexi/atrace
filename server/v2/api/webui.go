package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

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
	// conversation marks an entry that stands for a whole conversation (a day of it, or all of it).
	conversation bool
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

// visitorView is what a visitor sees of an entry. It is built field by field from an allow-list, so a field
// added to webEntry later is private until it is listed here: the words and pictures of what the owner
// published, the owner's replies that were published one by one, a quoted post only when it is public itself.
// Never other people's replies, internal ids, or the machine a conversation ran on (its source name carries
// the device, its native id is the session id).
func visitorView(x webEntry) webEntry {
	conversation := x.conversation
	v := webEntry{conversation: conversation, ChatSelf: x.ChatSelf, ChatPeer: x.ChatPeer, MessageCount: x.MessageCount, ChatKind: x.ChatKind,
		Ref: x.Ref, Gone: x.Gone, Dropped: x.Dropped, Public: x.Public, Alias: x.Alias, ID: x.ID, Type: x.Type, Source: x.Source, Actor: x.Actor, ActorID: x.ActorID,
		URL: x.URL, Observed: x.Observed, Quote: visitorPost(x.Quote, conversation), ReplyTo: visitorPost(x.ReplyTo, conversation)}
	v.Published = x.Published
	v.Post = visitorPost(x.Post, conversation)
	if v.Post != nil && v.ReplyTo == nil {
		v.Post.InReplyTo = ""
	}
	if conversation {
		v.ID, v.Source, v.ActorID = x.Ref, visitorConversationSource, ""
		if v.Post != nil {
			v.Post.ID = x.Ref
		}
		if x.Type == "Chat" {
			v.Actor = visitorConversationSource
			if v.Post != nil {
				v.Post.Author = visitorConversationSource
			}
		}
	}
	v.Replies = []webReply{}
	for _, r := range x.Replies {
		// a conversation is public as a whole; for a post only the replies that are public themselves
		if !conversation && !r.Public {
			continue
		}
		reply := webReply{Ref: r.Ref, Gone: r.Gone, Public: r.Public, Kind: r.Kind, IsSelf: r.IsSelf, Tools: r.Tools, Author: r.Author, AuthorID: r.AuthorID, Published: r.Published, Content: r.Content}
		if conversation {
			reply.AuthorID = ""
		}
		v.Replies = append(v.Replies, reply)
	}
	return v
}

// visitorConversationSource is what a visitor is told about where a conversation came from.
const visitorConversationSource = "chat"

func visitorPost(p *webPost, conversation bool) *webPost {
	if p == nil {
		return nil
	}
	v := &webPost{InReplyTo: p.InReplyTo, ID: p.ID, Author: p.Author, AuthorID: p.AuthorID, Title: p.Title, Content: p.Content, Published: p.Published, URL: p.URL, Images: p.Images, Videos: p.Videos}
	if conversation {
		v.AuthorID = ""
	}
	return v
}

type SiteConfig struct {
	File   string
	Title  string
	Footer string
}

func RegisterWebUI(mux *http.ServeMux, st *store.Store, webBuildDir string, noAuth bool, site SiteConfig) {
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
	// A visitor never makes a device refresh anything.
	refresh := func(r *http.Request, item store.BrowserItem) bool {
		return owner(r) && refreshItem(r, st, item)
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
		if !owner(r) && !st.IsPublicBlob(r.Context(), h) {
			http.NotFound(w, r)
			return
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
					// A visitor sees the post this one quotes or answers only if that post is public itself.
					if !owner(r) {
						if pub, _, err := st.WebPublication(ctx, "entry", target.ID); err != nil {
							return x, 0, err
						} else if pub == "" {
							quote = nil
						}
					}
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
			x.conversation = true
			x.Type, x.ChatKind, x.URL = "Chat", c.Kind, fmt.Sprintf("/c%d", c.ID)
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
		x := webEntry{conversation: true, Ref: ref, ID: ref, Type: "Chat", Source: c.Source, ChatKind: c.Kind, MessageCount: count, Actor: c.Source, Published: webTime(latestAt), Observed: webTime(item.TS), URL: url,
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
		if err == nil && refresh(r, item) {
			return st.WebConversation(r.Context(), id)
		}
		return item, err
	}
	mux.HandleFunc("GET /api/conversations/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, e := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if e != nil || id < 1 {
			http.NotFound(w, r)
			return
		}
		// A visitor reads a published conversation: the words and the names of the tools, and nothing about
		// the machine it ran on (working directory, device, session id, environment).
		if pub, _, e := st.WebPublication(r.Context(), "container", id); !owner(r) && (e != nil || pub == "") {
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
		if owner(r) && r.URL.Query().Get("branches") == "true" {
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
		if !owner(r) {
			c["meta"], c["nativeId"], c["source"] = json.RawMessage("{}"), "", visitorConversationSource
		}
		respond(w, map[string]any{"owner": owner(r), "container": c, "turns": out, "hasMultipleBranches": len(all) > len(active), "chatSelf": self, "chatPeer": peer})
	})
	list := func(r *http.Request) ([]webEntry, error) {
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
		if !owner(r) {
			person, visFilter = 0, "public"
		}
		filter := store.WebFilter{Types: typesFilter, Query: q.Get("q"), Regex: re, Person: person, Visibility: visFilter, Visitor: !owner(r)}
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
				if !owner(r) {
					x = visitorView(x)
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
		// Visitors read the same entries, but only those that are published.
		published := func(typ string, id int64) bool {
			if owner(r) {
				return true
			}
			ref, _, err := st.WebPublication(r.Context(), typ, id)
			return err == nil && ref != ""
		}
		send := func(w http.ResponseWriter, x webEntry) {
			if !owner(r) {
				x = visitorView(x)
			}
			respond(w, x)
		}
		ref := r.URL.Query().Get("ref")
		if m := regexp.MustCompile(`^d([1-9][0-9]*)-([0-9]{8})$`).FindStringSubmatch(ref); m != nil {
			id, err := strconv.ParseInt(m[1], 10, 64)
			day := m[2][:4] + "-" + m[2][4:6] + "-" + m[2][6:]
			_, dateErr := time.Parse("2006-01-02", day)
			item, e := st.WebConversation(r.Context(), id)
			if err != nil || dateErr != nil || e != nil || !published("container", id) {
				http.NotFound(w, r)
				return
			}
			turns, e := st.WebDayEntries(r.Context(), id, day, -1)
			if e == nil && len(turns) > 0 && refresh(r, item) {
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
			send(w, x)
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
		if !published(typ, id) {
			http.NotFound(w, r)
			return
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
			send(w, x)
			return
		}
		if id > 0 {
			items, err := st.WebTimeline(r.Context(), 1, 0, store.WebFilter{EntryID: id})
			if err == nil && len(items) > 0 && refresh(r, items[0]) {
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
				send(w, x)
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
				// Confirm goes ahead although public entries point at this one.
				Confirm bool `json:"confirm"`
			}
			if e = json.NewDecoder(r.Body).Decode(&req); e != nil {
				http.Error(w, e.Error(), 400)
				return
			}
			pub, alias, e := st.WebPublication(ctx, typ, id)
			also := []string{}
			if e == nil && req.Hidden != nil {
				if typ != "entry" || req.Public != nil || req.Alias != nil {
					http.Error(w, "invalid hide operation", 400)
					return
				}
				e = st.WebSetHidden(ctx, id, *req.Hidden, req.Confirm)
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
					for _, other := range p.Also {
						also = append(also, webRef("entry", other))
					}
				} else if !*req.Public && pub != "" {
					e = st.Unpublish(ctx, pub, req.Confirm)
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
			var d *store.DependentsError
			if errors.As(e, &d) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(409)
				_ = json.NewEncoder(w).Encode(dependentsBody(d))
				return
			}
			if e != nil {
				http.Error(w, e.Error(), 400)
				return
			}
			// also: the entries published along with this one, so the page can show them as public too
			respond(w, map[string]any{"also": also})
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
