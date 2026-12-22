// Package view decides what each reader sees of the core's facts: the owner everything, a visitor what the owner
// made public. docs/view.md says how; server/behavior/view pins it from outside.
package view

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/wangzexi/atrace/server/core"
	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schema string

// Options is what the view needs from the server around it.
type Options struct {
	Core *core.Core
	Dir  string // where view.sqlite lives
	// Auth turns a token into its scope ("admin", "write:<source>", …); an error means the token is not valid.
	Auth   func(token string) (string, error)
	WebDir string
	Title  string
	Footer string
}

type key struct{ source, id string }

// item is the owner's decision about one record.
type item struct {
	ref, source, id, alias, state string
}

type person struct {
	id       int64
	name     string
	accounts []key
}

// View answers readers. Its tables are guarded by mu; the core is only read.
type View struct {
	opt  Options
	core *core.Core
	cdb  *sql.DB // the core's database, read only
	vdb  *sql.DB

	mu      sync.RWMutex
	byKey   map[key]*item
	byRef   map[string]*item
	byAlias map[string]*item
	people  []*person // in the order shown: the first one has the public timeline
	owns    map[key]*person
	syncMu  sync.Mutex
	hub     hub
}

func open(path, pragmas string) (*sql.DB, error) {
	q := url.Values{"_pragma": strings.Split(pragmas, ";"), "_txlock": {"immediate"}}
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: path, RawQuery: q.Encode()}).String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	return db, nil
}

// New opens the view and catches up with the core.
func New(opt Options) (*View, error) {
	v := &View{opt: opt, core: opt.Core, byKey: map[key]*item{}, byRef: map[string]*item{}, byAlias: map[string]*item{}, owns: map[key]*person{}}
	dir, err := filepath.Abs(opt.Dir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	if v.cdb, err = open(opt.Core.Database(), "busy_timeout(5000);query_only(1)"); err != nil {
		return nil, err
	}
	if v.vdb, err = open(filepath.Join(dir, "view.sqlite"), "journal_mode(WAL);busy_timeout(5000);foreign_keys(1)"); err != nil {
		return nil, err
	}
	if _, err = v.vdb.Exec(schema); err != nil {
		return nil, err
	}
	if err = v.load(); err != nil {
		return nil, err
	}
	if err = v.sync(); err != nil {
		return nil, err
	}
	opt.Core.OnChange = v.changed
	return v, nil
}

// Close closes the databases.
func (v *View) Close() error {
	return errors.Join(v.cdb.Close(), v.vdb.Close())
}

func (v *View) load() error {
	rows, err := v.vdb.Query(`SELECT ref, source, id, COALESCE(alias, ''), state FROM item`)
	if err != nil {
		return err
	}
	for rows.Next() {
		it := &item{}
		if err := rows.Scan(&it.ref, &it.source, &it.id, &it.alias, &it.state); err != nil {
			rows.Close()
			return err
		}
		v.index(it)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	return v.loadPeople()
}

func (v *View) index(it *item) {
	v.byKey[key{it.source, it.id}], v.byRef[it.ref] = it, it
	if it.alias != "" {
		v.byAlias[it.alias] = it
	}
}

func (v *View) loadPeople() error {
	v.people, v.owns = nil, map[key]*person{}
	rows, err := v.vdb.Query(`SELECT id, name FROM person ORDER BY position, id`)
	if err != nil {
		return err
	}
	byID := map[int64]*person{}
	for rows.Next() {
		p := &person{}
		if err := rows.Scan(&p.id, &p.name); err != nil {
			rows.Close()
			return err
		}
		v.people, byID[p.id] = append(v.people, p), p
	}
	if err := rows.Close(); err != nil {
		return err
	}
	rows, err = v.vdb.Query(`SELECT source, id, person FROM person_account ORDER BY source, id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var k key
		var id int64
		if err := rows.Scan(&k.source, &k.id, &id); err != nil {
			return err
		}
		p := byID[id]
		p.accounts, v.owns[k] = append(p.accounts, k), p
	}
	return rows.Err()
}

const refAlphabet = "abcdefghijklmnopqrstuvwxyz0123456789"

func (v *View) newRef() string {
	for {
		var b [8]byte
		_, _ = rand.Read(b[:])
		for i := range b {
			b[i] = refAlphabet[int(b[i])%len(refAlphabet)]
		}
		if ref := string(b[:]); v.byRef[ref] == nil && v.byAlias[ref] == nil {
			return ref
		}
	}
}

// itemOf is the owner's decision about a record; a record nobody has looked at is private and has none yet.
func (v *View) itemOf(source, id string) *item {
	v.mu.RLock()
	defer v.mu.RUnlock()
	return v.byKey[key{source, id}]
}

// ensure gives every record in keys its ref, once and for all.
func (v *View) ensure(keys ...key) ([]*item, error) {
	out := make([]*item, len(keys))
	v.mu.RLock()
	missing := false
	for i, k := range keys {
		if out[i] = v.byKey[k]; out[i] == nil {
			missing = true
		}
	}
	v.mu.RUnlock()
	if !missing {
		return out, nil
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	tx, err := v.vdb.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var made []*item
	for i, k := range keys {
		if out[i] = v.byKey[k]; out[i] != nil {
			continue
		}
		it := &item{ref: v.newRef(), source: k.source, id: k.id, state: "private"}
		if _, err := tx.Exec(`INSERT INTO item(ref, source, id) VALUES(?,?,?)`, it.ref, it.source, it.id); err != nil {
			return nil, err
		}
		v.index(it)
		made, out[i] = append(made, it), it
	}
	if err := tx.Commit(); err != nil {
		for _, it := range made {
			delete(v.byKey, key{it.source, it.id})
			delete(v.byRef, it.ref)
		}
		return nil, err
	}
	return out, nil
}

// Who is asking.
type who int

const (
	visitor who = iota
	owner
	source // someone with a data source's token: not the owner
)

const cookie = "atrace_session"

func hash(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }

// whoIs reads the credentials of a request; ok is false when they are there but not valid.
func (v *View) whoIs(r *http.Request) (who, bool) {
	if auth := r.Header.Get("Authorization"); auth != "" {
		token, found := strings.CutPrefix(auth, "Bearer ")
		if !found {
			return visitor, false
		}
		scope, err := v.opt.Auth(token)
		switch {
		case err != nil:
			return visitor, false
		case scope == "admin":
			return owner, true
		}
		return source, true
	}
	if c, err := r.Cookie(cookie); err == nil {
		var n int
		if v.vdb.QueryRow(`SELECT count(*) FROM login WHERE hash=?`, hash(c.Value)).Scan(&n) == nil && n == 1 {
			return owner, true
		}
	}
	return visitor, true
}

func (v *View) startLogin(w http.ResponseWriter, r *http.Request) error {
	var b [32]byte
	_, _ = rand.Read(b[:])
	value := base64.RawURLEncoding.EncodeToString(b[:])
	if _, err := v.vdb.Exec(`INSERT INTO login(hash, created_at) VALUES(?,?)`, hash(value), time.Now().UnixMilli()); err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{Name: cookie, Value: value, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode,
		Secure: r.Header.Get("X-Forwarded-Proto") == "https", MaxAge: 365 * 24 * 3600})
	return nil
}

func (v *View) endLogin(w http.ResponseWriter, r *http.Request) error {
	if c, err := r.Cookie(cookie); err == nil {
		if _, err := v.vdb.Exec(`DELETE FROM login WHERE hash=?`, hash(c.Value)); err != nil {
			return err
		}
	}
	http.SetCookie(w, &http.Cookie{Name: cookie, Value: "", Path: "/", HttpOnly: true, MaxAge: -1})
	return nil
}

func write(w http.ResponseWriter, status int, v any) error {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	return json.NewEncoder(w).Encode(v)
}

func unauthorized() *core.Refusal {
	return core.Refuse(http.StatusUnauthorized, "unauthorized", "没有可用的令牌", "加请求头 Authorization: Bearer <令牌>，或先登录")
}

func forbidden() *core.Refusal {
	return core.Refuse(http.StatusForbidden, "forbidden", "这个令牌不能做这件事", "用主人的令牌")
}

func notFound() *core.Refusal {
	return core.Refuse(http.StatusNotFound, "not_found", "没有这个", "检查地址")
}

func stringReader(s string) *strings.Reader { return strings.NewReader(s) }
