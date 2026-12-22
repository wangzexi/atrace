package view

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/wangzexi/atrace/server/core"
)

// Register adds the view's routes to mux; the core's own routes are registered by the core.
func (v *View) Register(mux *http.ServeMux) {
	handle := func(pattern string, f func(http.ResponseWriter, *http.Request, who) (*core.Refusal, error), needs who) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			as, ok := v.whoIs(r)
			var no *core.Refusal
			var err error
			switch {
			case !ok:
				no = unauthorized()
			case needs == owner && as == visitor:
				no = unauthorized()
			case needs == owner && as != owner:
				no = forbidden()
			default:
				if err = v.sync(); err == nil {
					no, err = f(w, r, as)
				}
			}
			if err != nil {
				log.Printf("view: %s %s: %v", r.Method, r.URL.Path, err)
				no = core.Refuse(http.StatusInternalServerError, "internal", "服务端出错", "稍后原样重试")
			}
			if no != nil {
				no.Write(w)
			}
		})
	}
	handle("/api/timeline", func(w http.ResponseWriter, r *http.Request, as who) (*core.Refusal, error) {
		return v.timeline(w, r, as)
	}, visitor)
	handle("/api/items/", v.getItem, visitor)
	handle("/api/site", v.site, visitor)
	handle("/api/events", v.events, visitor)
	handle("/files/", v.file, visitor)
	handle("/admin/login", v.login, visitor)
	handle("/admin/logout", v.logout, visitor)
	handle("/admin/items/", v.adminItems, owner)
	handle("/admin/sources", v.sources, owner)
	handle("/admin/people", v.peopleRoute, owner)
	handle("/admin/people/", v.peopleRoute, owner)
	handle("/index.md", v.markdown, visitor)
	handle("/{page}", v.page, visitor)
	handle("/", v.static, visitor)
}

func notAllowed() *core.Refusal {
	return core.Refuse(http.StatusNotFound, "not_found", "没有这个接口", "接口见 docs/view.md")
}

func (v *View) site(w http.ResponseWriter, r *http.Request, as who) (*core.Refusal, error) {
	if r.Method != http.MethodGet {
		return notAllowed(), nil
	}
	return nil, write(w, http.StatusOK, map[string]any{"title": v.opt.Title, "footer": v.opt.Footer, "owner": as == owner})
}

func (v *View) login(w http.ResponseWriter, r *http.Request, as who) (*core.Refusal, error) {
	if r.Method != http.MethodPost {
		return notAllowed(), nil
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 4096))
	if err != nil {
		return nil, err
	}
	got, no := core.ReadBody(body, "登录", []core.Key{{Name: "token", Kind: "string"}})
	if no != nil {
		return no, nil
	}
	scope, err := v.opt.Auth(got["token"].(string))
	if err != nil || scope != "admin" {
		return unauthorized(), nil
	}
	if err := v.startLogin(w, r); err != nil {
		return nil, err
	}
	return nil, write(w, http.StatusOK, map[string]any{"owner": true})
}

func (v *View) logout(w http.ResponseWriter, r *http.Request, as who) (*core.Refusal, error) {
	if r.Method != http.MethodPost {
		return notAllowed(), nil
	}
	if err := v.endLogin(w, r); err != nil {
		return nil, err
	}
	return nil, write(w, http.StatusOK, map[string]any{})
}

func (v *View) lookupRef(ref string) *item {
	v.mu.RLock()
	defer v.mu.RUnlock()
	return v.byRef[ref]
}

// lookup finds an item by its ref or its alias.
func (v *View) lookup(name string) *item {
	v.mu.RLock()
	defer v.mu.RUnlock()
	if it := v.byRef[name]; it != nil {
		return it
	}
	return v.byAlias[name]
}

func (v *View) getItem(w http.ResponseWriter, r *http.Request, as who) (*core.Refusal, error) {
	if r.Method != http.MethodGet {
		return notAllowed(), nil
	}
	history := false
	for name, values := range r.URL.Query() {
		if name != "history" {
			return core.Refuse(http.StatusBadRequest, "unknown", "不认识查询参数 "+name, "只有 ?history=1").At(name, "", ""), nil
		}
		if len(values) != 1 || values[0] != "1" {
			return bad("history", "1", strings.Join(values, ","), "history 只能是 1", "写 ?history=1，或整个去掉"), nil
		}
		history = true
	}
	it := v.lookup(strings.TrimPrefix(r.URL.Path, "/api/items/"))
	if it == nil || !v.sees(as, it.source, it.id) {
		return notFound(), nil
	}
	var out map[string]any
	var err error
	if history {
		out, err = v.history(as, it)
	} else {
		out, err = v.full(as, it)
	}
	if err != nil || out == nil {
		return nil, err
	}
	return nil, write(w, http.StatusOK, out)
}

var states = map[string]bool{"private": true, "public": true, "deleted": true}

func (v *View) adminItems(w http.ResponseWriter, r *http.Request, as who) (*core.Refusal, error) {
	rest := strings.TrimPrefix(r.URL.Path, "/admin/items/")
	switch r.Method {
	case http.MethodGet:
		source, id, found := strings.Cut(rest, "/")
		if !found || id == "" {
			return notFound(), nil
		}
		e, err := v.entryOf(source, id)
		if err != nil || e == nil || e.kind == "account" {
			return notFound(), err
		}
		items, err := v.ensure(key{source, id})
		if err != nil {
			return nil, err
		}
		out := map[string]any{"ref": items[0].ref}
		if e.kind != "message" {
			out["state"] = v.stateOf(source, id)
		}
		return nil, write(w, http.StatusOK, out)
	case http.MethodPatch:
		return v.setState(w, r, rest)
	case http.MethodPut:
		ref, tail, _ := strings.Cut(rest, "/")
		if tail != "alias" {
			return notAllowed(), nil
		}
		return v.setAlias(w, r, ref)
	}
	return notAllowed(), nil
}

func (v *View) setState(w http.ResponseWriter, r *http.Request, ref string) (*core.Refusal, error) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 4096))
	if err != nil {
		return nil, err
	}
	got, no := core.ReadBody(body, "改状态", []core.Key{{Name: "state", Kind: "string", Check: func(value any) (string, string, string) {
		if s, _ := value.(string); !states[s] {
			return "private | public | deleted", "没有这种状态", "从 expected 里选一个"
		}
		return "", "", ""
	}}})
	if no != nil {
		return no, nil
	}
	it := v.lookupRef(ref)
	if it == nil {
		return notFound(), nil
	}
	if e, err := v.entryOf(it.source, it.id); err != nil {
		return nil, err
	} else if e != nil && e.kind == "message" {
		return core.Refuse(http.StatusConflict, "conflict", "消息没有自己的状态", "改它所在的会话").At("/state", "", ""), nil
	}
	state := got["state"].(string)
	before := v.reaches(it.source, it.id)
	v.mu.Lock()
	_, err = v.vdb.Exec(`UPDATE item SET state = ? WHERE ref = ?`, state, ref)
	if err == nil {
		it.state = state
	}
	v.mu.Unlock()
	if err != nil {
		return nil, err
	}
	v.hub.send("entries", before || v.reaches(it.source, it.id))
	return nil, write(w, http.StatusOK, map[string]any{"state": state})
}

var aliasRule = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{1,38})[a-z0-9]$`)
var reserved = map[string]bool{"admin": true, "api": true, "files": true, "login": true, "settings": true, "index": true}
var refShape = regexp.MustCompile(`^[a-z0-9]{8}$`)

func (v *View) setAlias(w http.ResponseWriter, r *http.Request, ref string) (*core.Refusal, error) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 4096))
	if err != nil {
		return nil, err
	}
	got, no := core.ReadBody(body, "别名", []core.Key{{Name: "alias", Kind: "string", Null: true, Check: func(value any) (string, string, string) {
		s, _ := value.(string)
		if !aliasRule.MatchString(s) || refShape.MatchString(s) || reserved[s] {
			return "3 到 40 个小写字母、数字或连字符", "别名不合规", "不能以连字符开头或结尾，不能是 8 位字母数字，不能叫 " + strings.Join(reservedNames(), " ")
		}
		return "", "", ""
	}}})
	if no != nil {
		return no, nil
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	it := v.byRef[ref]
	if it == nil {
		return notFound(), nil
	}
	alias, _ := got["alias"].(string)
	if other := v.byAlias[alias]; alias != "" && other != nil && other != it {
		return core.Refuse(http.StatusConflict, "conflict", "这个别名已经被别的内容用了", "换一个").At("/alias", "", strconv.Quote(alias)), nil
	}
	var value any
	if alias != "" {
		value = alias
	}
	if _, err := v.vdb.Exec(`UPDATE item SET alias = ? WHERE ref = ?`, value, ref); err != nil {
		return nil, err
	}
	delete(v.byAlias, it.alias)
	if it.alias = alias; alias != "" {
		v.byAlias[alias] = it
	}
	return nil, write(w, http.StatusOK, map[string]any{"alias": value})
}

func reservedNames() []string {
	return []string{"admin", "api", "files", "login", "settings", "index"}
}

func (v *View) sources(w http.ResponseWriter, r *http.Request, as who) (*core.Refusal, error) {
	if r.Method != http.MethodGet {
		return notAllowed(), nil
	}
	rows, err := v.cdb.Query(`SELECT r.source, count(DISTINCT r.n), max(x.received_at) FROM record r JOIN version x ON x.record = r.n
		GROUP BY r.source ORDER BY max(x.received_at) DESC, r.source`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []any{}
	for rows.Next() {
		var name string
		var n, at int64
		if err := rows.Scan(&name, &n, &at); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"name": name, "records": n, "last_received_at": at})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return nil, write(w, http.StatusOK, map[string]any{"sources": out})
}

func (v *View) events(w http.ResponseWriter, r *http.Request, as who) (*core.Refusal, error) {
	if r.Method != http.MethodGet {
		return notAllowed(), nil
	}
	ch, stop := v.hub.subscribe(as)
	defer stop()
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	beat := time.NewTicker(15 * time.Second)
	defer beat.Stop()
	ctrl := http.NewResponseController(w)
	fmt.Fprint(w, ": connected\n\n")
	for ctrl.Flush() == nil {
		select {
		case <-r.Context().Done():
			return nil, nil
		case <-beat.C:
			fmt.Fprint(w, ": heartbeat\n\n")
		case event := <-ch:
			fmt.Fprintf(w, "event: %s\ndata: {}\n\n", event)
		}
	}
	return nil, nil
}

// file serves a file to the owner, or to a visitor when a record they can see uses it.
func (v *View) file(w http.ResponseWriter, r *http.Request, as who) (*core.Refusal, error) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return notAllowed(), nil
	}
	hash := strings.TrimPrefix(r.URL.Path, "/files/")
	var mime string
	err := v.cdb.QueryRow(`SELECT mime FROM file WHERE sha256 = ?`, hash).Scan(&mime)
	if errors.Is(err, sql.ErrNoRows) {
		return notFound(), nil
	}
	if err != nil {
		return nil, err
	}
	if as != owner {
		users, err := v.vdb.Query(`SELECT source, id FROM cache_use WHERE hash = ?`, hash)
		if err != nil {
			return nil, err
		}
		seen := false
		for users.Next() && !seen {
			var k key
			if err := users.Scan(&k.source, &k.id); err != nil {
				users.Close()
				return nil, err
			}
			seen = v.reaches(k.source, k.id)
		}
		users.Close()
		if !seen {
			return notFound(), nil
		}
	}
	f, err := os.Open(v.core.FilePath(hash))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox")
	http.ServeContent(w, r, "", info.ModTime(), f)
	return nil, nil
}

// static serves the web page: a file of the build, or the page itself for any address that is not a file.
func (v *View) static(w http.ResponseWriter, r *http.Request, as who) (*core.Refusal, error) {
	if r.URL.Path == "/" && wantsMarkdown(w, r) {
		return v.markdown(w, r, as)
	}
	path := filepath.Join(v.opt.WebDir, filepath.FromSlash(strings.TrimPrefix(filepathClean(r.URL.Path), "/")))
	if info, err := os.Stat(path); err != nil || info.IsDir() {
		// A picture or script that is not there is not the page.
		if strings.HasPrefix(r.URL.Path, "/assets/") {
			return notFound(), nil
		}
		path = filepath.Join(v.opt.WebDir, "index.html")
	}
	if _, err := os.Stat(path); err != nil {
		return notFound(), nil
	}
	http.ServeFile(w, r, path)
	return nil, nil
}

func filepathClean(p string) string {
	return "/" + strings.Trim(filepath.ToSlash(filepath.Clean("/"+p)), "/")
}

// page is /<ref>.md for AI, and the web page for every other /<name>.
func (v *View) page(w http.ResponseWriter, r *http.Request, as who) (*core.Refusal, error) {
	if strings.HasSuffix(r.URL.Path, ".md") || v.lookup(strings.TrimPrefix(r.URL.Path, "/")) != nil && wantsMarkdown(w, r) {
		return v.markdown(w, r, as)
	}
	return v.static(w, r, as)
}

var _ = json.Marshal
