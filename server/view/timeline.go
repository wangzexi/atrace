package view

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/wangzexi/atrace/server/core"
)

var (
	// A quote is a repost with words of its own; as a timeline type, repost is one without.
	timelineTypes   = []string{"post", "quote", "comment", "repost", "like", "bookmark", "session"}
	timelineParams  = map[string]bool{"types": true, "q": true, "regex": true, "state": true, "person": true, "limit": true, "after": true}
	defaultPageSize = 50
	maxPageSize     = 500
)

// row is one card of the timeline: a record, or one day of a session.
type row struct {
	st, rec  int64
	day      string
	e        *entry
	count    int
	messages []string // the day's messages, for searching
}

func (r *row) cursor() string {
	return base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%d:%d:%s", r.st, r.rec, r.day)))
}

// after says whether r comes after the cursor in the timeline's order.
func (r *row) after(st, rec int64, day string) bool {
	switch {
	case r.st != st:
		return r.st < st
	case r.rec != rec:
		return r.rec < rec
	}
	return r.day < day
}

func bad(param, expected, got, message, hint string) *core.Refusal {
	return core.Refuse(http.StatusBadRequest, "invalid", message, hint).At(param, expected, got)
}

// page is what one request to the timeline asks for: its cards, and the cursor of the next page ("" at the end).
type page struct {
	rows  []*row
	items []*item
	next  string
}

// read answers the timeline's parameters; the JSON and the Markdown timeline are two ways of writing it.
func (v *View) read(r *http.Request, as who) (*page, *core.Refusal, error) {
	q := r.URL.Query()
	for _, name := range sortedParams(q) {
		if !timelineParams[name] {
			return nil, core.Refuse(http.StatusBadRequest, "unknown", "不认识查询参数 "+name, "可用：types q regex state person limit after").At(name, "", ""), nil
		}
	}
	one := func(name string) (string, bool, *core.Refusal) {
		values, has := q[name]
		if !has {
			return "", false, nil
		}
		if len(values) != 1 || values[0] == "" {
			return "", true, bad(name, "string", strings.Join(values, ","), name+" 要写一次，不能是空的", "写成 ?"+name+"=值，或整个去掉")
		}
		return values[0], true, nil
	}
	fail := func(no *core.Refusal) (*page, *core.Refusal, error) { return nil, no, nil }

	state, _, no := one("state")
	if no != nil {
		return fail(no)
	}
	if as != owner && (q.Has("person") || state == "private" || state == "deleted") {
		return fail(forbidden())
	}
	if state != "" && state != "private" && state != "public" && state != "deleted" {
		return fail(bad("state", "private | public | deleted", state, "state 写错了", "从 expected 里选一个"))
	}
	kinds := map[string]bool{}
	types, has, no := one("types")
	if no != nil {
		return fail(no)
	}
	if !has {
		types = strings.Join(timelineTypes, ",")
	}
	for _, t := range strings.Split(types, ",") {
		known := false
		for _, name := range timelineTypes {
			known = known || name == t
		}
		if !known {
			return fail(bad("types", strings.Join(timelineTypes, " | "), t, "没有这种类型", "types 用逗号分开，每个从 expected 里选"))
		}
		kinds[t] = true
	}
	text, _, no := one("q")
	if no != nil {
		return fail(no)
	}
	var pattern *regexp.Regexp
	if raw, has, no := one("regex"); no != nil {
		return fail(no)
	} else if has {
		if raw != "1" || text == "" {
			return fail(bad("regex", "1", raw, "regex 只能是 1，并且要配合 q", "写成 ?q=…&regex=1"))
		}
		var err error
		if pattern, err = regexp.Compile(text); err != nil {
			return fail(bad("q", "regular expression", text, "正则写得不对："+err.Error(), "检查括号和转义"))
		}
	}
	limit := defaultPageSize
	if raw, has, no := one("limit"); no != nil {
		return fail(no)
	} else if has {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > maxPageSize {
			return fail(bad("limit", fmt.Sprintf("1 到 %d 的整数", maxPageSize), raw, "limit 写错了", "写一个正整数"))
		}
		limit = n
	}
	var cst, crec int64
	var cday string
	cursored := false
	if raw, has, no := one("after"); no != nil {
		return fail(no)
	} else if has {
		b, err := base64.RawURLEncoding.DecodeString(raw)
		parts := strings.SplitN(string(b), ":", 3)
		if err != nil || len(parts) != 3 {
			return fail(bad("after", "上一页给的 next", raw, "after 不是这个时间线给的", "原样用上一页的 next"))
		}
		cst, err = strconv.ParseInt(parts[0], 10, 64)
		if err == nil {
			crec, err = strconv.ParseInt(parts[1], 10, 64)
		}
		if err != nil {
			return fail(bad("after", "上一页给的 next", raw, "after 不是这个时间线给的", "原样用上一页的 next"))
		}
		cday, cursored = parts[2], true
	}

	whose := v.firstPerson()
	if raw, has, no := one("person"); no != nil {
		return fail(no)
	} else if has {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id < 1 {
			return fail(bad("person", "人的编号，从 1 起", raw, "person 写错了", "用 /admin/people 里的 id"))
		}
		whose = v.personByID(id)
		if whose == nil {
			return fail(notFound())
		}
	}
	if err := v.sync(); err != nil {
		return nil, nil, err
	}
	rows, err := v.selected(as, whose, kinds, state)
	if err != nil {
		return nil, nil, err
	}
	if text != "" {
		if rows, err = v.search(as, rows, text, pattern); err != nil {
			return nil, nil, err
		}
	}
	start := 0
	if cursored {
		for start < len(rows) && !rows[start].after(cst, crec, cday) {
			start++
		}
	}
	out := &page{rows: rows[start:min(start+limit, len(rows))]}
	keys := make([]key, len(out.rows))
	for i, x := range out.rows {
		keys[i] = key{x.e.source, x.e.id}
	}
	if out.items, err = v.ensure(keys...); err != nil {
		return nil, nil, err
	}
	if start+limit < len(rows) && len(out.rows) > 0 {
		out.next = out.rows[len(out.rows)-1].cursor()
	}
	return out, nil, nil
}

func (v *View) timeline(w http.ResponseWriter, r *http.Request, as who) (*core.Refusal, error) {
	p, no, err := v.read(r, as)
	if no != nil || err != nil {
		return no, err
	}
	out := make([]any, 0, len(p.rows))
	for i, x := range p.rows {
		card, err := v.timelineCard(as, p.items[i], x)
		if err != nil {
			return nil, err
		}
		out = append(out, card)
	}
	var next any
	if p.next != "" {
		next = p.next
	}
	return nil, write(w, http.StatusOK, map[string]any{"items": out, "next": next})
}

func sortedParams(q map[string][]string) []string {
	names := make([]string, 0, len(q))
	for name := range q {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func (v *View) personByID(id int64) *person {
	v.mu.RLock()
	defer v.mu.RUnlock()
	for _, p := range v.people {
		if p.id == id {
			return p
		}
	}
	return nil
}

// rows are everything a person wrote, and the sessions they spoke in, as timeline cards.
func (v *View) rows(p *person, kinds map[string]bool) ([]*row, error) {
	if p == nil {
		return nil, nil
	}
	var out []*row
	var plain []any
	for _, k := range timelineTypes {
		if kinds[k] && k != "session" {
			plain = append(plain, k)
		}
	}
	if len(plain) > 0 {
		found, err := v.entries(`WHERE CASE WHEN quote = 1 THEN 'quote' ELSE kind END IN (`+strings.TrimSuffix(strings.Repeat("?,", len(plain)), ",")+`)
			AND (source, author) IN (SELECT source, id FROM person_account WHERE person = ?)`, append(plain, p.id)...)
		if err != nil {
			return nil, err
		}
		for _, e := range found {
			out = append(out, &row{st: e.when(), rec: e.rec, e: e})
		}
	}
	if kinds["session"] {
		sessions, err := v.entries(`WHERE kind = 'session' AND (source, id) IN (
			SELECT m.source, m.session FROM cache_entry m
			WHERE m.kind = 'message' AND (m.source, m.author) IN (SELECT source, id FROM person_account WHERE person = ?))`, p.id)
		if err != nil {
			return nil, err
		}
		for _, s := range sessions {
			messages, err := v.entries(`WHERE source = ? AND kind = 'message' AND session = ? AND gone = 0 ORDER BY COALESCE(ts, first_at), rec`, s.source, s.id)
			if err != nil {
				return nil, err
			}
			days := map[string]*row{}
			for _, m := range messages {
				d := day(m.when())
				x := days[d]
				if x == nil {
					x = &row{rec: s.rec, day: d, e: s}
					days[d] = x
					out = append(out, x)
				}
				x.count++
				x.st = m.when() // oldest first, so the last one wins
				x.messages = append(x.messages, m.id)
			}
		}
	}
	return out, nil
}

func (v *View) timelineCard(as who, it *item, x *row) (map[string]any, error) {
	r, err := v.latest(it.source, it.id)
	if err != nil || r == nil {
		return nil, err
	}
	card, err := v.card(as, it, r)
	if err != nil {
		return nil, err
	}
	if x.day != "" {
		card["day"], card["count"] = x.day, x.count
		// the last thing said in words that day: a tool call has none
		records, err := v.latestMany(it.source, x.messages)
		if err != nil {
			return nil, err
		}
		card["latest"] = ""
		for i := len(x.messages) - 1; i >= 0; i-- {
			if m := records[x.messages[i]]; m != nil && m.text("text") != "" {
				card["latest"] = m.text("text")
				break
			}
		}
		return card, nil
	}
	card["target"], err = v.targetJSON(as, it.source, r, map[key]bool{{it.source, it.id}: true})
	return card, err
}

// search keeps the rows with the words in what a reader sees of them.
func (v *View) search(as who, rows []*row, text string, pattern *regexp.Regexp) ([]*row, error) {
	match := func(s string) bool {
		if pattern != nil {
			return pattern.MatchString(s)
		}
		return strings.Contains(strings.ToLower(s), strings.ToLower(text))
	}
	names := map[key]string{}
	name := func(source, id string) (string, error) {
		if id == "" {
			return "", nil
		}
		if n, ok := names[key{source, id}]; ok {
			return n, nil
		}
		n, err := v.nameOf(as, source, id)
		names[key{source, id}] = n
		return n, err
	}
	var out []*row
	for _, x := range rows {
		hit := false
		if x.day != "" {
			s, err := v.latest(x.e.source, x.e.id)
			if err != nil {
				return nil, err
			}
			hit = s != nil && match(s.text("title"))
			records, err := v.latestMany(x.e.source, x.messages)
			if err != nil {
				return nil, err
			}
			for _, m := range records {
				hit = hit || match(m.text("text"))
			}
		} else {
			r, err := v.latest(x.e.source, x.e.id)
			if err != nil || r == nil {
				return nil, err
			}
			hit = match(r.text("text")) || match(r.text("title"))
			if !hit {
				n, err := name(x.e.source, r.text("author"))
				if err != nil {
					return nil, err
				}
				hit = n != "" && match(n)
			}
			if !hit && targeting[r.kind] && r.text("ref") != "" && (as == owner || v.stateOf(x.e.source, r.text("ref")) != "deleted") {
				t, err := v.latest(x.e.source, r.text("ref"))
				if err != nil {
					return nil, err
				}
				hit = t != nil && (match(t.text("text")) || match(t.text("title")))
			}
		}
		if hit {
			out = append(out, x)
		}
	}
	return out, nil
}

// selected are the cards a reader may see of a person's timeline, newest first.
func (v *View) selected(as who, whose *person, kinds map[string]bool, state string) ([]*row, error) {
	rows, err := v.rows(whose, kinds)
	if err != nil {
		return nil, err
	}
	keep := rows[:0]
	for _, x := range rows {
		s := v.stateOf(x.e.source, x.e.id)
		switch {
		case as != owner && s != "public":
		case as == owner && state == "" && s == "deleted":
		case as == owner && state != "" && s != state:
		default:
			keep = append(keep, x)
		}
	}
	rows = keep
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if a.st != b.st {
			return a.st > b.st
		}
		if a.rec != b.rec {
			return a.rec > b.rec
		}
		return a.day > b.day
	})
	return rows, nil
}
