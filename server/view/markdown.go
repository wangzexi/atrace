package view

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/wangzexi/atrace/server/core"
)

// markdown is a page for an AI to read: the words and who said them, with the same rules as the web page.
func (v *View) markdown(w http.ResponseWriter, r *http.Request, as who) (*core.Refusal, error) {
	if r.Method != http.MethodGet {
		return notAllowed(), nil
	}
	var b strings.Builder
	name := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/"), ".md")
	if name == "index" {
		rows, err := v.selected(as, v.firstPerson(), map[string]bool{"post": true, "comment": true, "repost": true, "like": true, "bookmark": true, "session": true}, "")
		if err != nil {
			return nil, err
		}
		b.WriteString("# " + v.opt.Title + "\n\n")
		for _, x := range rows[:min(len(rows), defaultPageSize)] {
			items, err := v.ensure(key{x.e.source, x.e.id})
			if err != nil {
				return nil, err
			}
			rec, err := v.latest(x.e.source, x.e.id)
			if err != nil || rec == nil {
				return nil, err
			}
			fmt.Fprintf(&b, "- [%s](/%s.md)\n", firstLine(rec), links(items[0]))
		}
	} else {
		it := v.lookup(name)
		if it == nil || !v.sees(as, it.source, it.id) {
			return notFound(), nil
		}
		if err := v.render(&b, as, it); err != nil {
			return nil, err
		}
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	_, err := w.Write([]byte(b.String()))
	return nil, err
}

func links(it *item) string {
	if it.alias != "" {
		return it.alias
	}
	return it.ref
}

func firstLine(r *record) string {
	for _, k := range []string{"title", "text"} {
		if s := strings.TrimSpace(r.text(k)); s != "" {
			line, _, _ := strings.Cut(s, "\n")
			return strings.NewReplacer("[", "(", "]", ")").Replace(line)
		}
	}
	return "（没有文字）"
}

func (v *View) render(b *strings.Builder, as who, it *item) error {
	r, err := v.latest(it.source, it.id)
	if err != nil || r == nil {
		return err
	}
	title := r.text("title")
	if title == "" {
		title = firstLine(r)
	}
	fmt.Fprintf(b, "# %s\n\n", title)
	if r.kind == "session" {
		messages, err := v.messages(as, it)
		if err != nil {
			return err
		}
		tools := map[string]int{}
		var names []string
		flush := func() {
			if len(names) == 0 {
				return
			}
			total := 0
			for _, n := range tools {
				total += n
			}
			fmt.Fprintf(b, "*调用了 %d 次工具：%s*\n\n", total, strings.Join(names, "、"))
			tools, names = map[string]int{}, nil
		}
		for _, m := range messages {
			card := m.(map[string]any)
			rec := card["record"].(map[string]any)
			text, _ := rec["text"].(string)
			used, _ := rec["tools"].([]any)
			for _, t := range used {
				name, _ := t.(string)
				if tools[name] == 0 {
					names = append(names, name)
				}
				tools[name]++
			}
			if text == "" {
				continue
			}
			flush()
			who := ""
			if a, ok := card["author"].(map[string]any); ok {
				who, _ = a["name"].(string)
			}
			fmt.Fprintf(b, "**%s**：%s\n\n", who, text)
		}
		flush()
		return nil
	}
	if a, err := v.authorJSON(as, it.source, r); err != nil {
		return err
	} else if m, ok := a.(map[string]any); ok {
		fmt.Fprintf(b, "作者：%v\n\n", m["name"])
	}
	if text := r.text("text"); text != "" {
		b.WriteString(text + "\n\n")
	}
	if t, err := v.targetJSON(as, it.source, r, map[key]bool{{it.source, it.id}: true}); err != nil {
		return err
	} else if m, ok := t.(map[string]any); ok {
		rec := m["record"].(map[string]any)
		quoted, _ := rec["text"].(string)
		if a, ok := m["author"].(map[string]any); ok {
			quoted = fmt.Sprintf("%v：%s", a["name"], quoted)
		}
		b.WriteString("> " + strings.ReplaceAll(quoted, "\n", "\n> ") + "\n\n")
	}
	replies, err := v.replies(as, it)
	if err != nil {
		return err
	}
	if len(replies) > 0 {
		b.WriteString("## 回复\n\n")
		for _, reply := range replies {
			card := reply.(map[string]any)
			rec := card["record"].(map[string]any)
			who := ""
			if a, ok := card["author"].(map[string]any); ok {
				who, _ = a["name"].(string)
			}
			text, _ := rec["text"].(string)
			fmt.Fprintf(b, "- **%s**：%s\n", who, text)
		}
	}
	return nil
}
