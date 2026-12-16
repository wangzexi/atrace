package api

import (
	"bufio"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/wangzexi/atrace/server/v2/rawlog"
	"github.com/wangzexi/atrace/server/v2/store"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

func NewHandler(st *store.Store) http.Handler {
	return NewHandlerWithOptions(st, false)
}

func NewHandlerWithOptions(st *store.Store, noAuth bool) http.Handler {
	return newHandler(st, noAuth, "")
}

func NewHandlerWithRaw(st *store.Store, noAuth bool, rawDir string) http.Handler {
	return newHandler(st, noAuth, rawDir)
}

func newHandler(st *store.Store, noAuth bool, rawDir string) http.Handler {
	var publicationMu sync.Mutex
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		scope := "admin"
		var e error
		if !noAuth {
			auth := strings.Fields(r.Header.Get("Authorization"))
			if len(auth) != 2 || !strings.EqualFold(auth[0], "Bearer") {
				http.Error(w, "unauthorized", 401)
				return
			}
			scope, e = st.AuthToken(auth[1])
			if e != nil {
				http.Error(w, "unauthorized", 401)
				return
			}
		}
		ctx := r.Context()
		path := r.URL.Path
		if (r.Method == "POST" && (path == "/v1/publish" || strings.HasSuffix(path, "/delete"))) || (r.Method == "DELETE" && strings.HasPrefix(path, "/v1/publish/")) {
			publicationMu.Lock()
			defer publicationMu.Unlock()
		}
		respond := func(v any) { w.Header().Set("Content-Type", "application/json"); json.NewEncoder(w).Encode(v) }
		fail := func(err error) {
			var m *store.MissingError
			var c *store.ConflictError
			var d *store.DependentsError
			switch {
			case errors.As(err, &m):
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(422)
				json.NewEncoder(w).Encode(m)
			case errors.As(err, &c):
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(409)
				json.NewEncoder(w).Encode(c)
			case errors.As(err, &d):
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(409)
				json.NewEncoder(w).Encode(dependentsBody(d))
			case errors.Is(err, store.ErrForbidden):
				http.Error(w, "forbidden", 403)
			case errors.Is(err, sql.ErrNoRows):
				http.Error(w, "not found", 404)
			default:
				http.Error(w, err.Error(), 400)
			}
		}
		admin := func() bool {
			if scope != "admin" {
				http.Error(w, "forbidden", 403)
				return false
			}
			return true
		}
		parseID := func(s string) (int64, error) {
			id, e := strconv.ParseInt(s, 10, 64)
			if e != nil || id <= 0 {
				return 0, fmt.Errorf("invalid id")
			}
			return id, nil
		}
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		if strings.HasPrefix(path, "/v1/blobs/") {
			hash := strings.TrimPrefix(path, "/v1/blobs/")
			switch r.Method {
			case "HEAD":
				if scope != "admin" && !strings.HasPrefix(scope, "write:") {
					if _, ok := st.CanReadBlob(ctx, scope, hash); !ok {
						http.Error(w, "forbidden", 403)
						return
					}
				}
				ok, e := st.HasBlob(hash)
				if e != nil || !ok {
					http.NotFound(w, r)
					return
				}
				w.WriteHeader(200)
			case "PUT":
				if scope != "admin" && !strings.HasPrefix(scope, "write:") {
					http.Error(w, "forbidden", 403)
					return
				}
				_, e := st.PutBlob(hash, http.MaxBytesReader(w, r.Body, 100<<20))
				if e != nil {
					fail(e)
					return
				}
				w.WriteHeader(201)
			case "GET":
				mime, ok := st.CanReadBlob(ctx, scope, hash)
				if !ok {
					http.Error(w, "forbidden", 403)
					return
				}
				f, e := st.OpenBlob(hash)
				if e != nil {
					http.NotFound(w, r)
					return
				}
				defer f.Close()
				if mime != "" {
					w.Header().Set("Content-Type", mime)
				}
				io.Copy(w, f)
			default:
				w.WriteHeader(405)
			}
			return
		}
		if path == "/v1/refresh/stream" && r.Method == "GET" {
			streamRefresh(w, r, st, scope)
			return
		}
		if id, ok := strings.CutPrefix(path, "/v1/refresh/"); ok && r.Method == "POST" {
			if err := answerRefresh(r, st, scope, id); err != nil {
				fail(err)
				return
			}
			w.WriteHeader(204)
			return
		}
		if path == "/v1/put" && r.Method == "POST" {
			data, e := io.ReadAll(io.LimitReader(r.Body, (4<<20)+1))
			if e != nil || len(data) > 4<<20 {
				http.Error(w, "batch too large", 413)
				return
			}
			if !utf8.Valid(data) {
				http.Error(w, "invalid UTF-8", 400)
				return
			}
			sc := bufio.NewScanner(strings.NewReader(string(data)))
			sc.Buffer(make([]byte, 4096), 4<<20)
			records := []store.PutRecord{}
			for sc.Scan() {
				if strings.TrimSpace(sc.Text()) == "" {
					http.Error(w, "empty line", 400)
					return
				}
				if len(records) >= 1000 {
					http.Error(w, "too many records", 413)
					return
				}
				var rec store.PutRecord
				if e = json.Unmarshal(sc.Bytes(), &rec); e != nil {
					fail(e)
					return
				}
				records = append(records, rec)
			}
			if e = sc.Err(); e != nil {
				fail(e)
				return
			}
			if e = st.PutBatch(ctx, scope, records); e != nil {
				fail(e)
				return
			}
			if rawDir != "" {
				batch := rawlog.NewBatchWriter(rawDir)
				for _, rec := range records {
					if len(rec.Raw) > 0 && string(rec.Raw) != "null" {
						if e = batch.Append(rec.Source, rec.NativeID, rec.ObservedAt, rec.Raw); e != nil {
							http.Error(w, "core saved; raw archive: "+e.Error(), 500)
							return
						}
					}
				}
				if e = batch.Close(); e != nil {
					http.Error(w, "core saved; raw archive: "+e.Error(), 500)
					return
				}
			}
			respond(map[string]bool{"ok": true})
			return
		}
		if r.Method == "GET" {
			switch path {
			case "/v1/search":
				v, e := st.Search(ctx, scope, r.URL.Query().Get("q"), limit)
				if e != nil {
					fail(e)
					return
				}
				respond(v)
				return
			case "/v1/containers":
				v, e := st.ListContainers(ctx, scope, r.URL.Query().Get("kind"), limit)
				if e != nil {
					fail(e)
					return
				}
				respond(v)
				return
			case "/v1/stats":
				v, e := st.BrowserStats(ctx, scope)
				if e != nil {
					fail(e)
					return
				}
				respond(v)
				return
			case "/v1/publications":
				if !admin() {
					return
				}
				v, e := st.ListPublications(ctx)
				if e != nil {
					fail(e)
					return
				}
				respond(v)
				return
			case "/v1/conversations":
				v, e := st.BrowserContainers(ctx, scope)
				if e != nil {
					fail(e)
					return
				}
				respond(v)
				return
			case "/v1/timeline":
				offset, err := strconv.Atoi(r.URL.Query().Get("offset"))
				if err != nil && r.URL.Query().Get("offset") != "" {
					http.Error(w, "invalid offset", 400)
					return
				}
				v, e := st.BrowserTimeline(ctx, scope, limit, offset, r.URL.Query().Get("source"), r.URL.Query().Get("kind"))
				if e != nil {
					fail(e)
					return
				}
				respond(v)
				return
			}
			if strings.HasPrefix(path, "/v1/containers/") {
				id, e := parseID(strings.TrimPrefix(path, "/v1/containers/"))
				if e != nil {
					fail(e)
					return
				}
				branches := r.URL.Query().Get("branches")
				if branches != "" && branches != "true" && branches != "false" {
					http.Error(w, "invalid branches", 400)
					return
				}
				v, e := st.ReadContainerEntries(ctx, scope, id, branches == "true")
				if e != nil {
					fail(e)
					return
				}
				respond(v)
				return
			}
		}
		if r.Method == "POST" && strings.HasSuffix(path, "/delete") {
			if !admin() {
				return
			}
			var e error
			if strings.HasPrefix(path, "/v1/entries/") {
				id, err := parseID(strings.TrimSuffix(strings.TrimPrefix(path, "/v1/entries/"), "/delete"))
				if err != nil {
					fail(err)
					return
				}
				if r.URL.Query().Get("confirm") != "true" {
					if e = st.CheckDependents(ctx, id); e != nil {
						fail(e)
						return
					}
				}
				e = st.DeleteEntry(ctx, id)
			} else if strings.HasPrefix(path, "/v1/containers/") {
				id, err := parseID(strings.TrimSuffix(strings.TrimPrefix(path, "/v1/containers/"), "/delete"))
				if err != nil {
					fail(err)
					return
				}
				e = st.DeleteContainer(ctx, id)
			} else {
				http.NotFound(w, r)
				return
			}
			if e != nil {
				fail(e)
				return
			}
			respond(map[string]bool{"ok": true})
			return
		}
		if path == "/v1/publish" && r.Method == "POST" {
			if !admin() {
				return
			}
			var req struct {
				EntryID     int64  `json:"entry_id"`
				ContainerID int64  `json:"container_id"`
				Alias       string `json:"alias"`
			}
			if e = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); e != nil {
				fail(e)
				return
			}
			var p store.Publication
			if req.EntryID > 0 && req.ContainerID == 0 {
				p, e = st.PublishEntry(ctx, req.EntryID, req.Alias)
			} else if req.ContainerID > 0 && req.EntryID == 0 {
				p, e = st.PublishContainer(ctx, req.ContainerID, req.Alias)
			} else {
				fail(fmt.Errorf("specify one target"))
				return
			}
			if e != nil {
				fail(e)
				return
			}
			respond(p)
			return
		}
		if strings.HasPrefix(path, "/v1/publish/") && r.Method == "DELETE" {
			if !admin() {
				return
			}
			ref := strings.TrimPrefix(path, "/v1/publish/")
			if typ, id, e := st.WebResolve(ctx, ref); e == nil && typ == "entry" && r.URL.Query().Get("confirm") != "true" {
				if e = st.CheckDependents(ctx, id); e != nil {
					fail(e)
					return
				}
			}
			e = st.Unpublish(ctx, ref)
			if e != nil {
				fail(e)
				return
			}
			respond(map[string]bool{"ok": true})
			return
		}
		http.NotFound(w, r)
	})
}
