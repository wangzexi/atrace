package core

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// issue is one thing wrong with a request, told the way a compiler tells it.
type issue struct {
	Code     string `json:"code"`
	Path     string `json:"path"`
	Line     int    `json:"line,omitempty"`
	Column   int    `json:"column,omitempty"`
	Expected string `json:"expected,omitempty"`
	Got      string `json:"got,omitempty"`
	Suggest  string `json:"suggest,omitempty"`
	Message  string `json:"message"`
	Hint     string `json:"hint"`
	at       int    // byte offset in the body, turned into Line and Column once, at the end
}

type refusal struct {
	status int
	issues []issue
}

func refuse(status int, code, message, hint string) *refusal {
	return &refusal{status, []issue{{Code: code, Message: message, Hint: hint}}}
}

// rule is what one key may hold.
type rule struct {
	kind     string // "id", "source", "string", "boolean", "integer", "sha256", "array", "object", "any"
	nullable bool
	min      uint64 // smallest integer
}

func (r rule) expected() string {
	name := r.kind
	if name == "id" || name == "source" {
		name = "string"
	}
	if r.nullable && r.kind != "any" {
		name += " | null"
	}
	return name
}

type field struct {
	key string
	rule
}

var (
	envelope = []field{{"type", rule{kind: "string"}}, {"source", rule{kind: "source"}}, {"id", rule{kind: "id"}}, {"raw", rule{kind: "any", nullable: true}}}

	id       = rule{kind: "id"}
	maybeID  = rule{kind: "id", nullable: true}
	name     = rule{kind: "string"}
	text     = rule{kind: "string", nullable: true}
	array    = rule{kind: "array"}
	whenever = rule{kind: "integer", nullable: true, min: 1}

	author, ts, files, body = field{"author", id}, field{"ts", whenever}, field{"files", array}, field{"text", text}
	ref, link               = field{"ref", id}, field{"url", text}

	typeNames = []string{"account", "session", "post", "comment", "repost", "like", "bookmark", "message"}
	// content is every key of a whole record beyond the envelope.
	content = map[string][]field{
		"account":  {{"name", name}, {"is_self", rule{kind: "boolean"}}},
		"session":  {{"title", text}, {"head", maybeID}, {"meta", rule{kind: "object"}}, ts},
		"post":     {author, body, {"title", text}, link, files, ts},
		"comment":  {author, ref, body, link, files, ts},
		"repost":   {author, ref, body, link, files, ts},
		"like":     {author, ref, ts},
		"bookmark": {author, ref, ts},
		"message":  {author, {"session", id}, {"ref", maybeID}, body, files, {"tools", array}, ts},
	}
	metaFields = []field{{"platform", text}, {"cwd", text}, {"device", text}, {"environment", text}}
	fileFields = []field{{"kind", name}, {"sha256", rule{kind: "sha256", nullable: true}}, {"original_url", text}, {"name", text}, {"still_sha256", rule{kind: "sha256", nullable: true}}}
)

// record is a checked submission.
type record struct {
	source, id, kind string
	body             []byte // canonical JSON without raw: equal records have equal bytes
	raw              []byte // nil when there is none
}

type checker struct {
	b       []byte
	issues  []issue
	missing []issue // files not uploaded yet
}

// at marks where in the body an issue is; lines are counted from 1, so Line 1 only says "has a place".
func (c *checker) at(offset int, i issue) issue {
	i.at, i.Line = min(offset, len(c.b)), 1
	return i
}

func (c *checker) add(offset int, i issue) { c.issues = append(c.issues, c.at(offset, i)) }

// refusal orders the issues by their place in the body and turns offsets into lines and columns
// (counted in characters, from 1) in one pass over it.
func (c *checker) refusal(status int) *refusal {
	sort.SliceStable(c.issues, func(i, j int) bool {
		a, b := c.issues[i], c.issues[j]
		if a.at != b.at {
			return a.at < b.at
		}
		return a.Path < b.Path
	})
	line, column, done := 1, 1, 0
	for i := range c.issues {
		for done < c.issues[i].at {
			r, size := utf8.DecodeRune(c.b[done:])
			done += size
			column++
			if r == '\n' {
				line, column = line+1, 1
			}
		}
		c.issues[i].Line, c.issues[i].Column = line, column
	}
	return &refusal{status, c.issues}
}

func (c *checker) got(n *node) string { return string(c.b[n.at:n.end]) }

func (c *checker) invalid(n *node, path, expected, message, hint string) {
	c.add(n.at, issue{Code: "invalid", Path: path, Expected: expected, Got: c.got(n), Message: message, Hint: hint})
}

func escape(key string) string {
	return strings.ReplaceAll(strings.ReplaceAll(key, "~", "~0"), "/", "~1")
}

// duplicates reports every key written twice, at any depth.
func (c *checker) duplicates(n *node, path string) {
	seen := map[string]bool{}
	for i, child := range n.kids {
		p := path + "/" + strconv.Itoa(i)
		if n.kind == '{' {
			k := n.keys[i]
			p = path + "/" + escape(k)
			if seen[k] {
				c.add(n.keyAt[i], issue{Code: "duplicate", Path: p, Message: "键 " + k + " 写了两遍", Hint: "只留一个"})
				continue
			}
			seen[k] = true
		}
		c.duplicates(child, p)
	}
}

// object requires exactly the wanted keys and checks each value.
func (c *checker) object(n *node, path, what string, want []field, each func(field, *node, string)) {
	present := map[string]bool{}
	for i, k := range n.keys {
		if present[k] {
			continue // already reported
		}
		present[k] = true
		p := path + "/" + escape(k)
		j := slices.IndexFunc(want, func(f field) bool { return f.key == k })
		if j < 0 {
			i2 := issue{Code: "unknown", Path: p, Message: what + " 没有 " + k + " 这个键", Hint: "删掉它"}
			if !anyType(k) {
				keys := make([]string, len(want))
				for i, f := range want {
					keys[i] = f.key
				}
				if s := nearest(k, keys); s != "" {
					i2.Suggest, i2.Hint = s, "把 "+k+" 改成 "+s
					if n.get(s) != nil {
						i2.Hint = s + " 已经写了，删掉 " + k
					}
				}
			}
			c.add(n.keyAt[i], i2)
			continue
		}
		c.value(want[j].rule, n.kids[i], p)
		if each != nil {
			each(want[j], n.kids[i], p)
		}
	}
	for _, f := range want {
		if !present[f.key] {
			hint := "加上 " + strconv.Quote(f.key) + "，没有值就写 null"
			switch {
			case f.kind == "array":
				hint = "加上 " + strconv.Quote(f.key) + "，没有内容就写 []"
			case !f.nullable:
				hint = "加上 " + strconv.Quote(f.key) + "，类型是 " + f.expected()
			}
			c.add(n.at, issue{Code: "missing", Path: path + "/" + f.key, Expected: f.expected(), Message: what + " 缺少 " + f.key, Hint: hint})
		}
	}
}

func (c *checker) value(r rule, n *node, path string) {
	if r.kind == "any" {
		return
	}
	if n.kind == 'z' {
		if !r.nullable {
			hint := "给一个 " + r.expected()
			if r.kind == "array" {
				hint = "没有内容写 []"
			}
			c.invalid(n, path, r.expected(), "这里不能是 null", hint)
		}
		return
	}
	absent := "给一个 " + r.expected()
	if r.nullable {
		absent = "没有值就写 null"
	}
	switch r.kind {
	case "string", "id", "source":
		switch {
		case n.kind != 's':
			c.invalid(n, path, r.expected(), "这里要字符串", "加引号；"+absent)
		case n.text == "":
			c.invalid(n, path, r.expected(), "字符串不能是空的", absent)
		case strings.ContainsRune(n.text, 0):
			c.invalid(n, path, r.expected(), "字符串里有空字符", "去掉 \\u0000")
		case r.kind == "id" && !validID(n.text):
			c.invalid(n, path, r.expected(), "这个 ID 不能放进读取地址", "不要含空格、控制字符、? # %，按 / 分开后不要有空段、. 或 ..")
		case r.kind == "source" && !validSource(n.text):
			c.invalid(n, path, r.expected(), "来源名不合规", "只用小写字母、数字和 -")
		}
	case "boolean":
		if n.kind != 'b' {
			c.invalid(n, path, r.expected(), "这里要布尔值", "写 true 或 false，不加引号")
		}
	case "integer":
		v, err := strconv.ParseUint(n.text, 10, 64)
		if n.kind != 'n' || err != nil || v < r.min || v > 1<<53-1 {
			c.invalid(n, path, r.expected(), "这里要正整数", "直接写数字，不带引号、小数点和指数，不超过 2^53−1；不知道就写 null")
		}
	case "sha256":
		if n.kind != 's' || !validHash(n.text) {
			c.invalid(n, path, r.expected(), "这里要文件的 SHA-256", "写 64 位小写十六进制")
		}
	case "array":
		if n.kind != '[' {
			c.invalid(n, path, r.expected(), "这里要数组", "没有内容写 []")
		}
	case "object":
		if n.kind != '{' {
			c.invalid(n, path, r.expected(), "这里要对象", "写成 {…}")
		}
	}
}

// nested checks what is inside meta, tools and files.
func (c *checker) nested(hasFile func(string) (bool, error), failed *error) func(field, *node, string) {
	return func(f field, n *node, path string) {
		switch {
		case f.key == "meta" && n.kind == '{':
			c.object(n, path, "meta", metaFields, nil)
		case f.key == "tools" && n.kind == '[':
			for i, tool := range n.kids {
				c.value(name, tool, path+"/"+strconv.Itoa(i))
			}
		case f.key == "files" && n.kind == '[':
			for i, item := range n.kids {
				p := path + "/" + strconv.Itoa(i)
				if item.kind != '{' {
					c.invalid(item, p, "object", "附件要写成对象", "写成 {…}，五个键都写上")
					continue
				}
				c.object(item, p, "附件", fileFields, func(f field, v *node, path string) {
					if f.key == "sha256" && v.kind == 'z' {
						if u := item.get("original_url"); u != nil && u.kind == 'z' {
							c.invalid(v, path, "sha256", "附件既没有哈希也没有网址", "先上传文件并写 sha256，或写 original_url")
						}
					}
					if f.kind != "sha256" || v.kind != 's' || !validHash(v.text) {
						return
					}
					ok, err := hasFile(v.text)
					if err != nil {
						*failed = err
					} else if !ok {
						c.missing = append(c.missing, c.at(v.at, issue{Code: "missing_file", Path: path, Got: c.got(v), Message: "引用的文件还没上传", Hint: "先 PUT /api/files/" + v.text + "，再交这条记录"}))
					}
				})
			}
		}
	}
}

// check reads one submitted record. allowed is the only source the caller may write, "" for any.
// recorded says which type (source, id) already is, "" if it is new.
func check(b []byte, allowed string, hasFile func(string) (bool, error), recorded func(source, id string) (string, error)) (*record, *refusal, error) {
	c := &checker{b: b}
	root, bad := parse(b)
	if root == nil {
		c.add(bad, issue{Code: "syntax", Message: "请求体不是合法的 UTF-8 JSON", Hint: "检查这个位置：一次只交一个对象，不能有多余的逗号"})
		return nil, c.refusal(http.StatusBadRequest), nil
	}
	if root.kind != '{' {
		c.add(root.at, issue{Code: "invalid", Expected: "object", Message: "请求体要是一个对象", Hint: "一次交一条记录，写成 {…}"})
		return nil, c.refusal(http.StatusBadRequest), nil
	}
	if s := root.get("source"); allowed != "" && s != nil && s.kind == 's' && s.text != allowed {
		c.add(s.at, issue{Code: "forbidden", Path: "/source", Expected: strconv.Quote(allowed), Got: c.got(s), Message: "这个令牌不能写别的来源", Hint: "source 写 " + allowed + "，或换一个令牌"})
		return nil, c.refusal(http.StatusForbidden), nil
	}
	c.duplicates(root, "")
	kind := root.get("type").str()
	specific, known := content[kind]
	var failed error
	if !known {
		// Without a type there is no shape to compare with: only the envelope is checked.
		for _, f := range envelope[:3] {
			n := root.get(f.key)
			switch {
			case n == nil:
				c.add(root.at, issue{Code: "missing", Path: "/" + f.key, Expected: f.expected(), Message: "缺少 " + f.key, Hint: "每条记录都要有 type、source、id"})
			case f.key == "type":
				i := issue{Code: "invalid", Path: "/type", Expected: strings.Join(typeNames, " | "), Got: c.got(n), Message: "没有这种类型", Hint: "从 expected 里选一个"}
				if s := nearest(n.str(), typeNames); s != "" {
					i.Suggest, i.Hint = s, "把类型改成 "+s
				}
				c.add(n.at, i)
			default:
				c.value(f.rule, n, "/"+f.key)
			}
		}
	} else {
		want := envelope
		if slices.ContainsFunc(specific, func(f field) bool { return root.get(f.key) != nil }) {
			want = slices.Concat(envelope, specific)
		}
		c.object(root, "", kind, want, c.nested(hasFile, &failed))
	}
	if failed != nil {
		return nil, nil, failed
	}
	status := 0
	if len(c.issues) > 0 {
		status = http.StatusBadRequest
	}
	source, key := root.get("source").str(), root.get("id").str()
	if known && source != "" && key != "" {
		old, err := recorded(source, key)
		if err != nil {
			return nil, nil, err
		}
		if old != "" && old != kind {
			n := root.get("type")
			c.add(n.at, issue{Code: "conflict", Path: "/type", Expected: strconv.Quote(old), Got: c.got(n), Message: "这个 (source, id) 已经是 " + old, Hint: "同一条记录不能换类型：改用别的 id"})
			if status == 0 {
				status = http.StatusConflict
			}
		}
	}
	if len(c.missing) > 0 {
		c.issues = append(c.issues, c.missing...)
		if status == 0 {
			status = http.StatusUnprocessableEntity
		}
	}
	if status != 0 {
		return nil, c.refusal(status), nil
	}
	whole := root.value().(map[string]any)
	raw := whole["raw"]
	delete(whole, "raw")
	out := &record{source: source, id: key, kind: kind}
	var err error
	if out.body, err = canonical(whole); err != nil {
		return nil, nil, err
	}
	if raw != nil {
		if out.raw, err = canonical(raw); err != nil {
			return nil, nil, err
		}
	}
	return out, nil, nil
}

// canonical writes JSON with sorted keys and numbers as they were spelled.
func canonical(v any) ([]byte, error) {
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, fmt.Errorf("encode record: %w", err)
	}
	return bytes.TrimSuffix(out.Bytes(), []byte("\n")), nil
}

func validSource(s string) bool {
	return s != "" && strings.Trim(s, "abcdefghijklmnopqrstuvwxyz0123456789-") == ""
}

// validID: the ID goes into the read address as it is.
func validID(s string) bool {
	if strings.IndexFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) || strings.ContainsRune("?#%", r) }) >= 0 {
		return false
	}
	for _, part := range strings.Split(s, "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return true
}

func validHash(s string) bool {
	return len(s) == 64 && strings.Trim(s, "0123456789abcdef") == ""
}

func anyType(key string) bool {
	for _, list := range content {
		if slices.ContainsFunc(list, func(f field) bool { return f.key == key }) {
			return true
		}
	}
	return false
}

// nearest is the candidate within two edits of a misspelling, or "".
func nearest(word string, candidates []string) string {
	best, found := 3, ""
	for _, c := range candidates {
		row := make([]int, len(c)+1)
		for j := range row {
			row[j] = j
		}
		for i := 1; i <= len(word); i++ {
			diagonal := row[0]
			row[0] = i
			for j := 1; j <= len(c); j++ {
				cost := 1
				if word[i-1] == c[j-1] {
					cost = 0
				}
				diagonal, row[j] = row[j], min(diagonal+cost, row[j]+1, row[j-1]+1)
			}
		}
		if row[len(c)] < best {
			best, found = row[len(c)], c
		}
	}
	return found
}
