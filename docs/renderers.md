# Renderers

A renderer optionally adapts an entry's text for display. Renderers are built into the web page for now; data sources never reference them. The core stores neutral facts.

Each renderer declares source glob patterns and optionally kinds. The picker chooses a matching exact source before a glob, then the longest matching glob; a kind constraint breaks a tie. With no match, Markdown is rendered by default, with raw HTML disabled. Plain-text renderers preserve line breaks and link addresses, and some also display emoji.

External renderers are a later step: an executable would read one entry as JSON on stdin and write HTML on stdout, cached by the server. They are not loaded or run today.

## One rule for "who draws this"

`pickRenderer(source, kind)` is the only rule. `kind` is the entry's type (`Create`, `Announce`, `Like`, `Add`, `Chat`). The page shell draws nothing of its own about any platform or kind: it asks, and uses the answer.

A renderer is a match rule plus what it draws:

- **`card`** draws the entry in the timeline. For a post it is also the post's own page (the same component with the detail flag).
- **`page`** (optional) is for what has a page of its own at an address of its own: a conversation, at `/c<id>`. It loads its data itself.

The built-in renderers:

| name | matches | draws |
|---|---|---|
| `weibo`, `xiaohongshu`, `plain` | their `source` globs | the default post card, with their own way of drawing the words (emoji, links) |
| `conversation` | `kind=Chat` | the conversation card and the conversation page |
| `markdown` | everything else (fallback) | the default post card, words as Markdown |

There is no `text` slot and no per-slot fallback. `postRenderer(name, body, match)` is the shared part: the default post card takes a `body` (how the words are drawn) and passes it down to the quote card, the replies and the picture gallery. Reuse is ordinary code: Weibo and Xiaohongshu call the same emoji helper. A renderer that wants a different card writes a component of its own.

The "show more" clamp is part of the default post body (a shared component), not a framework concept.

### Limits to know

- **A conversation page does not know its source.** `/c<id>` is an address; the page is picked before the conversation is loaded, so the default `conversation` renderer draws it. A renderer that matches `kind=Chat` with a source glob does win for the card in the timeline (the entry has a source), but not for the page opened by address. Fixing that means choosing the page after the data is loaded, which `Chats` does not do today.
- **A visitor never sees the source of a conversation.** It is always `chat` for them (the real name carries the machine's name), so per-source conversation renderers only apply for the owner.
- **`page` fetches its own data.** `Chats` loads the conversation, reloads when the branch switch or the public switch changes, and owns its windowed scroll. Moving that into a shell loader is a separate, larger change.
- **Not decided:** how an external renderer (above) returns a card and a page.
