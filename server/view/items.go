package view

import (
	"sort"
	"strings"
)

var targeting = map[string]bool{"comment": true, "repost": true, "like": true, "bookmark": true}

// stateOf is what the owner decided; what nobody has looked at is private.
func (v *View) stateOf(source, id string) string {
	if it := v.itemOf(source, id); it != nil {
		return it.state
	}
	return "private"
}

// sees says whether this reader may open the record on its own.
func (v *View) sees(w who, source, id string) bool {
	e, err := v.entryOf(source, id)
	if err != nil || e == nil || e.kind == "account" {
		return false
	}
	if w == owner {
		return true
	}
	if e.kind == "message" {
		return e.session != "" && v.stateOf(source, e.session) == "public"
	}
	return v.stateOf(source, id) == "public"
}

// listed says whether the record is on a page of its own kind: what the owner has not deleted, what a visitor may see.
func (v *View) listed(w who, source, id string) bool {
	if w == owner {
		return v.stateOf(source, id) != "deleted"
	}
	return v.sees(w, source, id)
}

// reaches says whether a visitor can see the record at all: on its own, or shown inside something public.
func (v *View) reaches(source, id string) bool {
	if v.sees(visitor, source, id) {
		return true
	}
	seen := map[key]bool{{source, id}: true}
	queue := []key{{source, id}}
	for len(queue) > 0 {
		k := queue[0]
		queue = queue[1:]
		if v.stateOf(k.source, k.id) == "deleted" {
			continue
		}
		referrers, err := v.entries(`WHERE source = ? AND ref = ? AND kind IN ('comment','repost','like','bookmark')`, k.source, k.id)
		if err != nil {
			return false
		}
		for _, r := range referrers {
			rk := key{r.source, r.id}
			if seen[rk] {
				continue
			}
			if v.sees(visitor, r.source, r.id) {
				return true
			}
			seen[rk] = true
			queue = append(queue, rk)
		}
	}
	return false
}

func (v *View) firstPerson() *person {
	v.mu.RLock()
	defer v.mu.RUnlock()
	if len(v.people) == 0 {
		return nil
	}
	return v.people[0]
}

func (v *View) personOf(source, id string) *person {
	v.mu.RLock()
	defer v.mu.RUnlock()
	return v.owns[key{source, id}]
}

// recordJSON is a version as a reader gets it: without the facts about the machine, which only the owner reads.
func recordJSON(w who, r *record) map[string]any {
	out := make(map[string]any, len(r.fields))
	for k, val := range r.fields {
		if k == "meta" && w != owner {
			continue
		}
		out[k] = val
	}
	return out
}

// nameOf is what an author is called: the person's name when the account is someone's, else the account's own.
// The names the owner gave to other people are the owner's notes: a visitor reads the account's name.
func (v *View) nameOf(w who, source, id string) (string, error) {
	if p := v.personOf(source, id); p != nil && (w == owner || p == v.firstPerson()) {
		return p.name, nil
	}
	account, err := v.latest(source, id)
	if err != nil {
		return "", err
	}
	if account != nil && account.text("name") != "" {
		return account.text("name"), nil
	}
	return "", nil
}

func (v *View) authorJSON(w who, source string, r *record) (any, error) {
	id := r.text("author")
	if id == "" {
		return nil, nil
	}
	name, err := v.nameOf(w, source, id)
	if err != nil {
		return nil, err
	}
	if name == "" { // an account nobody sent: whose it is, is not known
		return nil, nil
	}
	p := v.personOf(source, id)
	out := map[string]any{"name": name, "self": p != nil && p == v.firstPerson()}
	if w == owner {
		out["person"] = nil
		if p != nil {
			out["person"] = p.id
		}
	}
	return out, nil
}

// targetJSON is what a record points at, shown inside it, even when the owner has not made that public.
func (v *View) targetJSON(w who, source string, r *record, seen map[key]bool) (any, error) {
	id := r.text("ref")
	if !targeting[r.kind] || id == "" || seen[key{source, id}] {
		return nil, nil
	}
	e, err := v.entryOf(source, id)
	if err != nil || e == nil || e.kind == "account" || (w != owner && v.stateOf(source, id) == "deleted") {
		return nil, err
	}
	t, err := v.latest(source, id)
	if err != nil || t == nil {
		return nil, err
	}
	out := map[string]any{"ref": nil, "record": recordJSON(w, t)}
	if w == owner || v.stateOf(source, id) == "public" {
		items, err := v.ensure(key{source, id})
		if err != nil {
			return nil, err
		}
		out["ref"] = items[0].ref
	}
	if out["author"], err = v.authorJSON(w, source, t); err != nil {
		return nil, err
	}
	seen[key{source, id}] = true
	if out["target"], err = v.targetJSON(w, source, t, seen); err != nil {
		return nil, err
	}
	return out, nil
}

// card is an item as the timeline and the replies show it.
func (v *View) card(w who, it *item, r *record) (map[string]any, error) {
	v.mu.RLock()
	alias, state := it.alias, it.state
	v.mu.RUnlock()
	out := map[string]any{"ref": it.ref, "alias": nil, "record": recordJSON(w, r)}
	if alias != "" {
		out["alias"] = alias
	}
	var err error
	if out["author"], err = v.authorJSON(w, it.source, r); err != nil {
		return nil, err
	}
	if w == owner && r.kind != "message" {
		out["state"] = state
	}
	return out, nil
}

// full is one item opened: its card, what it points at, its replies, and for a session its messages.
func (v *View) full(w who, it *item) (map[string]any, error) {
	r, err := v.latest(it.source, it.id)
	if err != nil || r == nil {
		return nil, err
	}
	out, err := v.card(w, it, r)
	if err != nil {
		return nil, err
	}
	if out["target"], err = v.targetJSON(w, it.source, r, map[key]bool{{it.source, it.id}: true}); err != nil {
		return nil, err
	}
	switch r.kind {
	case "session":
		out["messages"], err = v.messages(w, it)
	case "message", "account":
	default:
		out["replies"], err = v.replies(w, it)
	}
	return out, err
}

// replies is the whole thread under a record: the comments on it and the comments on those, oldest first.
// Each comment's own ref says whom it answers.
func (v *View) replies(w who, it *item) ([]any, error) {
	var found []*entry
	asked := map[string]bool{it.id: true}
	for queue := []string{it.id}; len(queue) > 0; queue = queue[1:] {
		direct, err := v.entries(`WHERE source = ? AND kind = 'comment' AND ref = ?`, it.source, queue[0])
		if err != nil {
			return nil, err
		}
		for _, e := range direct {
			if !asked[e.id] {
				asked[e.id] = true
				found = append(found, e)
				queue = append(queue, e.id)
			}
		}
	}
	sort.SliceStable(found, func(i, j int) bool {
		if a, b := found[i].when(), found[j].when(); a != b {
			return a < b
		}
		return found[i].rec < found[j].rec
	})
	out := []any{}
	for _, e := range found {
		if !v.listed(w, e.source, e.id) {
			continue
		}
		items, err := v.ensure(key{e.source, e.id})
		if err != nil {
			return nil, err
		}
		r, err := v.latest(e.source, e.id)
		if err != nil || r == nil {
			return nil, err
		}
		reply, err := v.card(w, items[0], r)
		if err != nil {
			return nil, err
		}
		out = append(out, reply)
	}
	return out, nil
}

func (v *View) messages(w who, it *item) ([]any, error) {
	found, err := v.entries(`WHERE source = ? AND kind = 'message' AND session = ? ORDER BY COALESCE(ts, first_at), rec`, it.source, it.id)
	if err != nil {
		return nil, err
	}
	keys := make([]key, len(found))
	ids := make([]string, len(found))
	for i, e := range found {
		keys[i], ids[i] = key{e.source, e.id}, e.id
	}
	items, err := v.ensure(keys...)
	if err != nil {
		return nil, err
	}
	records, err := v.latestMany(it.source, ids)
	if err != nil {
		return nil, err
	}
	out := make([]any, 0, len(found))
	for i := range found {
		r := records[ids[i]]
		if r == nil {
			continue
		}
		message, err := v.card(w, items[i], r)
		if err != nil {
			return nil, err
		}
		out = append(out, message)
	}
	return out, nil
}

// latestMany reads the latest version of many records of one source.
func (v *View) latestMany(source string, ids []string) (map[string]*record, error) {
	out := make(map[string]*record, len(ids))
	for start := 0; start < len(ids); start += 500 {
		chunk := ids[start:min(start+500, len(ids))]
		args := []any{source}
		for _, id := range chunk {
			args = append(args, id)
		}
		rows, err := v.cdb.Query(`SELECT r.id, r.type, x.body, x.received_at FROM record r JOIN version x ON x.n = (SELECT max(n) FROM version WHERE record = r.n)
			WHERE r.source = ? AND r.id IN (`+strings.TrimSuffix(strings.Repeat("?,", len(chunk)), ",")+`)`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id, kind, body string
			var at int64
			if err := rows.Scan(&id, &kind, &body, &at); err != nil {
				rows.Close()
				return nil, err
			}
			if out[id], err = decode(kind, body, at); err != nil {
				rows.Close()
				return nil, err
			}
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// history is every version, as the same reader sees a record.
func (v *View) history(w who, it *item) (map[string]any, error) {
	all, err := v.versions(it.source, it.id)
	if err != nil {
		return nil, err
	}
	out := make([]any, len(all))
	for i, r := range all {
		m := recordJSON(w, r)
		m["received_at"] = r.receivedAt
		out[i] = m
	}
	return map[string]any{"versions": out}, nil
}
