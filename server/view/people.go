package view

import (
	"encoding/json"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/wangzexi/atrace/server/core"
)

var accountKeys = []core.Key{{Name: "source", Kind: "source"}, {Name: "id", Kind: "id"}}
var personKeys = []core.Key{{Name: "name", Kind: "string"}, {Name: "accounts", Kind: "array", Items: accountKeys}}

func (v *View) accountName(k key) (string, error) {
	a, err := v.latest(k.source, k.id)
	if err != nil || a == nil || a.text("name") == "" {
		return k.id, err
	}
	return a.text("name"), nil
}

func (v *View) accountJSON(k key) (map[string]any, error) {
	name, err := v.accountName(k)
	return map[string]any{"source": k.source, "id": k.id, "name": name}, err
}

func (v *View) peopleRoute(w http.ResponseWriter, r *http.Request, as who) (*core.Refusal, error) {
	rest := strings.Trim(strings.TrimPrefix(r.URL.Path, "/admin/people"), "/")
	switch {
	case rest == "" && r.Method == http.MethodGet:
		return v.listPeople(w)
	case rest == "" && r.Method == http.MethodPost:
		return v.savePerson(w, r, 0)
	case rest == "order" && r.Method == http.MethodPut:
		return v.orderPeople(w, r)
	case rest != "" && rest != "order" && (r.Method == http.MethodPut || r.Method == http.MethodDelete):
		id, err := strconv.ParseInt(rest, 10, 64)
		if err != nil || v.personByID(id) == nil {
			return notFound(), nil
		}
		if r.Method == http.MethodDelete {
			v.mu.Lock()
			_, err = v.vdb.Exec(`DELETE FROM person WHERE id = ?`, id)
			if err == nil {
				err = v.loadPeople()
			}
			v.mu.Unlock()
			if err != nil {
				return nil, err
			}
			v.hub.send("entries", true)
			return nil, write(w, http.StatusOK, map[string]any{})
		}
		return v.savePerson(w, r, id)
	}
	return notAllowed(), nil
}

func (v *View) listPeople(w http.ResponseWriter) (*core.Refusal, error) {
	v.mu.RLock()
	people := append([]*person(nil), v.people...)
	v.mu.RUnlock()
	out := []any{}
	for _, p := range people {
		accounts := []any{}
		for _, k := range p.accounts {
			a, err := v.accountJSON(k)
			if err != nil {
				return nil, err
			}
			accounts = append(accounts, a)
		}
		out = append(out, map[string]any{"id": p.id, "name": p.name, "accounts": accounts})
	}
	found, err := v.entries(`WHERE kind = 'account' AND gone = 0 ORDER BY source, id`)
	if err != nil {
		return nil, err
	}
	offered := []any{}
	for _, e := range found {
		if v.personOf(e.source, e.id) != nil {
			continue
		}
		a, err := v.accountJSON(key{e.source, e.id})
		if err != nil {
			return nil, err
		}
		offered = append(offered, a)
	}
	return nil, write(w, http.StatusOK, map[string]any{"people": out, "offered": offered})
}

// savePerson creates a person (id 0) or replaces the name and accounts of one.
func (v *View) savePerson(w http.ResponseWriter, r *http.Request, id int64) (*core.Refusal, error) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	got, no := core.ReadBody(body, "人", personKeys)
	if no != nil {
		return no, nil
	}
	var accounts []key
	seen := map[key]bool{}
	for i, item := range got["accounts"].([]any) {
		m := item.(map[string]any)
		k := key{m["source"].(string), m["id"].(string)}
		at := "/accounts/" + strconv.Itoa(i)
		if seen[k] {
			return core.Refuse(http.StatusBadRequest, "duplicate", "这个账号写了两遍", "只留一个").At(at, "", ""), nil
		}
		seen[k] = true
		accounts = append(accounts, k)
	}
	for i, k := range accounts {
		at := "/accounts/" + strconv.Itoa(i)
		e, err := v.entryOf(k.source, k.id)
		if err != nil {
			return nil, err
		}
		if e == nil || e.kind != "account" {
			return core.Refuse(http.StatusNotFound, "not_found", "核心里没有这个账号", "先让数据源提交这个账号").At(at, "", k.source+"/"+k.id), nil
		}
		if p := v.personOf(k.source, k.id); p != nil && p.id != id {
			return core.Refuse(http.StatusConflict, "conflict", "这个账号已经属于「"+p.name+"」", "先从他那里拿掉").At(at, "", k.source+"/"+k.id), nil
		}
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	tx, err := v.vdb.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	name := got["name"].(string)
	if id == 0 {
		var last int
		if err := tx.QueryRow(`SELECT COALESCE(max(position), 0) FROM person`).Scan(&last); err != nil {
			return nil, err
		}
		res, err := tx.Exec(`INSERT INTO person(name, position) VALUES(?, ?)`, name, last+1)
		if err != nil {
			return nil, err
		}
		if id, err = res.LastInsertId(); err != nil {
			return nil, err
		}
	} else {
		if _, err := tx.Exec(`UPDATE person SET name = ? WHERE id = ?`, name, id); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(`DELETE FROM person_account WHERE person = ?`, id); err != nil {
			return nil, err
		}
	}
	for _, k := range accounts {
		if _, err := tx.Exec(`INSERT INTO person_account(source, id, person) VALUES(?,?,?)`, k.source, k.id, id); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if err := v.loadPeople(); err != nil {
		return nil, err
	}
	v.hub.send("entries", true)
	return nil, write(w, http.StatusOK, map[string]any{"id": id})
}

func (v *View) orderPeople(w http.ResponseWriter, r *http.Request) (*core.Refusal, error) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	got, no := core.ReadBody(body, "顺序", []core.Key{{Name: "people", Kind: "array"}})
	if no != nil {
		return no, nil
	}
	var ids []int64
	seen := map[int64]bool{}
	for i, item := range got["people"].([]any) {
		n, ok := item.(json.Number)
		id, err := n.Int64()
		at := "/people/" + strconv.Itoa(i)
		switch {
		case !ok || err != nil:
			return core.Refuse(http.StatusBadRequest, "invalid", "这里要人的 id", "写整数").At(at, "integer", ""), nil
		case v.personByID(id) == nil:
			return core.Refuse(http.StatusBadRequest, "invalid", "没有这个人", "用 /admin/people 里的 id").At(at, "", n.String()), nil
		case seen[id]:
			return core.Refuse(http.StatusBadRequest, "duplicate", "这个人写了两遍", "只留一个").At(at, "", n.String()), nil
		}
		seen[id] = true
		ids = append(ids, id)
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if len(ids) != len(v.people) {
		all := make([]int64, len(v.people))
		for i, p := range v.people {
			all[i] = p.id
		}
		sort.Slice(all, func(i, j int) bool { return all[i] < all[j] })
		return core.Refuse(http.StatusBadRequest, "invalid", "要列出所有的人，一个不能少", "现有的人的 id：每个都要写").At("/people", "所有人的 id", string(body)), nil
	}
	tx, err := v.vdb.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	for i, id := range ids {
		if _, err := tx.Exec(`UPDATE person SET position = ? WHERE id = ?`, i+1, id); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if err := v.loadPeople(); err != nil {
		return nil, err
	}
	v.hub.send("entries", true)
	return nil, write(w, http.StatusOK, map[string]any{})
}
