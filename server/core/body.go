package core

import (
	"encoding/json"
	"net/http"
	"strconv"
)

// Request bodies of the view layer are read as strictly as records, with the same errors.

// Key is one key of a body and what it may hold.
type Key struct {
	Name string
	Kind string // "string", "integer", "array", "object"
	Null bool
	// Items, for an array: every item is an object with exactly these keys.
	Items []Key
	// Check says what is wrong with a value that has the right kind: what was expected, what is wrong, how to fix it.
	Check func(value any) (expected, message, hint string)
}

// Refusal is an answer with errors in the shape docs/core.md describes.
type Refusal struct{ r *refusal }

// Refuse is a refusal with one error.
func Refuse(status int, code, message, hint string) *Refusal {
	return &Refusal{refuse(status, code, message, hint)}
}

// At says where the one error is: a JSON pointer or a query parameter, what was expected and what was got.
func (f *Refusal) At(path, expected, got string) *Refusal {
	f.r.issues[0].Path, f.r.issues[0].Expected, f.r.issues[0].Got = path, expected, got
	return f
}

// Status is the HTTP status.
func (f *Refusal) Status() int { return f.r.status }

// Write sends the refusal.
func (f *Refusal) Write(w http.ResponseWriter) { reject(w, f.r) }

func (k Key) field() field {
	return field{k.Name, rule{kind: k.Kind, nullable: k.Null}}
}

// ReadBody reads a body that must be an object with exactly the given keys. Values come back as Go values:
// strings, json.Number, []any, map[string]any and nil.
func ReadBody(b []byte, what string, keys []Key) (map[string]any, *Refusal) {
	c := &checker{b: b}
	root, bad := parse(b)
	if root == nil {
		c.add(bad, issue{Code: "syntax", Message: "请求体不是合法的 UTF-8 JSON", Hint: "检查这个位置：不能有多余的逗号"})
		return nil, &Refusal{c.refusal(http.StatusBadRequest)}
	}
	if root.kind != '{' {
		c.add(root.at, issue{Code: "invalid", Expected: "object", Message: "请求体要是一个对象", Hint: "写成 {…}"})
		return nil, &Refusal{c.refusal(http.StatusBadRequest)}
	}
	c.duplicates(root, "")
	want := make([]field, len(keys))
	for i, k := range keys {
		want[i] = k.field()
	}
	c.object(root, "", what, want, func(f field, n *node, path string) {
		var k Key
		for _, candidate := range keys {
			if candidate.Name == f.key {
				k = candidate
			}
		}
		if n.kind == 'z' {
			return
		}
		if k.Items != nil && n.kind == '[' {
			items := make([]field, len(k.Items))
			for i, item := range k.Items {
				items[i] = item.field()
			}
			for i, kid := range n.kids {
				p := path + "/" + strconv.Itoa(i)
				if kid.kind != '{' {
					c.invalid(kid, p, "object", "这里要对象", "写成 {…}")
					continue
				}
				c.object(kid, p, f.key+" 的一项", items, nil)
			}
			return
		}
		wrong := false
		for _, i := range c.issues {
			wrong = wrong || i.Path == path
		}
		if k.Check != nil && !wrong {
			if expected, message, hint := k.Check(n.value()); message != "" {
				c.invalid(n, path, expected, message, hint)
			}
		}
	})
	if len(c.issues) > 0 {
		return nil, &Refusal{c.refusal(http.StatusBadRequest)}
	}
	return root.value().(map[string]any), nil
}

// Number reads an integer that ReadBody returned.
func Number(v any) int64 {
	n, _ := v.(json.Number)
	i, _ := n.Int64()
	return i
}
