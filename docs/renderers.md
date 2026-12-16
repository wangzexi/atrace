# Renderers

A renderer optionally adapts an entry's text for display. Renderers are built into the web page for now; data sources never reference them. The core stores neutral facts.

Each renderer declares source glob patterns and optionally kinds. The picker chooses a matching exact source before a glob, then the longest matching glob; a kind constraint breaks a tie. With no match, Markdown is rendered by default, with raw HTML disabled. Plain-text renderers preserve line breaks and link addresses, and some also display emoji.

External renderers are a later step: an executable would read one entry as JSON on stdin and write HTML on stdout, cached by the server. They are not loaded or run today.

## Direction: one renderer, two occasions (designed, not built)

Today there are two selection mechanisms: `pickRenderer(source, kind)` chooses how a post's text is drawn, and a fixed table (`kindRegistry.ts`) sends `Chat` to the conversation card and page. Choosing "who draws this" should be one rule, so the direction is:

- **A renderer is a match rule plus one function.** The rule is what it is today: `source` globs and optionally `kind`, most specific wins. The function receives the neutral data and an occasion, and returns the content to show.
- **Two occasions.** `card` is the summary in the timeline; `page` is the page that opens from it. A renderer decides both, so one that only cares about one of them hands the other to the default.
- **The shell owns the frame, the renderer owns the content.** The shell draws what every entry shares: author line, time, action buttons, routing, the page container. It does not know any platform or any word such as "conversation".
- **The default renderer covers every case.** A post is a Markdown card; a container of kind `ai` is today's conversation card and conversation page. Chat stops being a special case of the shell and becomes the default renderer's answer for that kind. A source that wants its own conversation page writes a renderer that matches it.
- **No slots.** There is no `text` slot and no per-slot fallback. Emoji replacement is a detail of how the Weibo renderer draws; Weibo and Xiaohongshu share a helper function, which is what code reuse is for. A framework concept for it would only add rules (who calls it, what happens when only some slots exist).
- **The unit is what the occasion shows.** For `card` and `page` of a post the unit is one entry; for a conversation it is the container with its entries. The shell asks the data API for the right unit; the renderer never fetches.

Not decided: how an external renderer (see above) returns `card` and `page`, and whether the clamp ("show more") belongs to the shell or to each renderer. Both wait for the first real external renderer.

Why not now: nothing is blocked. Conversations display correctly and no source needs its own page. The change is a refactor of `pickRenderer`, `kindRegistry.ts` and `Content.tsx`, and it gets no harder by waiting.
