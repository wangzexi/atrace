package view

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/wangzexi/atrace/server/core"
)

// wantsMarkdown says whether a page address is asked for as Markdown; a browser never names text/markdown.
func wantsMarkdown(w http.ResponseWriter, r *http.Request) bool {
	w.Header().Add("Vary", "Accept")
	return strings.Contains(r.Header.Get("Accept"), "text/markdown")
}

// markdown is a page for an AI to read: the words and who said them, with the same rules as the web page.
func (v *View) markdown(w http.ResponseWriter, r *http.Request, as who) (*core.Refusal, error) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return notAllowed(), nil
	}
	var b strings.Builder
	name := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/"), ".md")
	if name == "index" || name == "" {
		if no, err := v.timelineMarkdown(&b, r, as); no != nil || err != nil {
			return no, err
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

const guide = `> 给读这个页面的程序（AI）：这是只读的 Markdown 版本，不用执行脚本。
>
> - 搜索：` + "`/index.md?q=关键词`，加 `regex=1`" + ` 按正则匹配。
> - 类型：` + "`types=post,quote,comment,repost,like,bookmark,session`" + `，逗号分隔（quote 是带评语的转发）；不写就是全部。
> - 翻页：用每页末尾的「下一页」；` + "`limit`" + ` 改每页条数，最多 500。
> - 单条：` + "`/<标识>.md`" + `，方括号里的就是标识；帖子带评论，会话是完整记录。

`

var typeNames = map[string]string{"post": "原创", "quote": "转发", "comment": "回复", "repost": "转发", "like": "点赞", "bookmark": "收藏", "session": "会话"}

// timelineMarkdown is one page of the timeline, with the same parameters as /api/timeline.
func (v *View) timelineMarkdown(b *strings.Builder, r *http.Request, as who) (*core.Refusal, error) {
	p, no, err := v.read(r, as)
	if no != nil || err != nil {
		return no, err
	}
	b.WriteString("# " + v.opt.Title + "\n\n" + guide)
	for i, x := range p.rows {
		card, err := v.timelineCard(as, p.items[i], x)
		if err != nil {
			return nil, err
		}
		if card == nil {
			continue
		}
		rec := card["record"].(map[string]any)
		get := func(k string) string { s, _ := rec[k].(string); return s }
		fmt.Fprintf(b, "[%s]", links(p.items[i]))
		if x.day != "" || x.e.ts != nil {
			d := day(x.st)
			fmt.Fprintf(b, " %s-%s-%s", d[:4], d[4:6], d[6:])
		}
		if a, ok := card["author"].(map[string]any); ok {
			fmt.Fprintf(b, " %v", a["name"])
		}
		fmt.Fprintf(b, " %s\n\n", typeNames[x.e.kind])
		words := get("text")
		if x.day != "" {
			words, _ = card["latest"].(string)
		}
		for _, s := range []string{get("title"), words} {
			if s = strings.TrimSpace(s); s != "" {
				b.WriteString(s + "\n\n")
			}
		}
		quoteMarkdown(b, card["target"])
	}
	if p.next == "" {
		b.WriteString("已到最后一页。\n")
		return nil, nil
	}
	q := r.URL.Query()
	q.Set("after", p.next)
	fmt.Fprintf(b, "[下一页](/index.md?%s)\n", q.Encode())
	return nil, nil
}

// quoteMarkdown writes what a record points at, as a quotation.
func quoteMarkdown(b *strings.Builder, target any) {
	m, ok := target.(map[string]any)
	if !ok {
		return
	}
	rec := m["record"].(map[string]any)
	var parts []string
	for _, k := range []string{"title", "text"} {
		if s, _ := rec[k].(string); strings.TrimSpace(s) != "" {
			parts = append(parts, strings.TrimSpace(s))
		}
	}
	quoted := strings.Join(parts, "\n")
	if a, ok := m["author"].(map[string]any); ok {
		quoted = fmt.Sprintf("%v：%s", a["name"], quoted)
	}
	b.WriteString("> " + strings.ReplaceAll(quoted, "\n", "\n> ") + "\n\n")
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
	} else {
		quoteMarkdown(b, t)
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
