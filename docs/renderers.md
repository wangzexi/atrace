# Renderers

A renderer optionally adapts an entry's text for display. Renderers are built into the web page for now; data sources never reference them. The core stores neutral facts.

Each renderer declares source glob patterns and optionally kinds. The picker chooses a matching exact source before a glob, then the longest matching glob; a kind constraint breaks a tie. With no match, Markdown is rendered by default, with raw HTML disabled. Plain-text renderers preserve line breaks and link addresses, and some also display emoji.

External renderers are a later step: an executable would read one entry as JSON on stdin and write HTML on stdout, cached by the server. They are not loaded or run today.

## One rule for "who draws this"

One entry shape serves every kind: a superset, and each consumer uses the part it needs. A post fills the words, pictures, quote and replies; a conversation fills its messages as the replies, plus `meta`, `createdAt`, `updatedAt`, `hasMultipleBranches`; a card in the timeline is the same entry with only a few of them filled (title, latest words, time). The page's own parameters ride in the address after `?` (`?branches=true`), and the shell reads the entry with them.

`pickRenderer(source, kind)` is the only rule. `kind` is the entry's type (`Create`, `Announce`, `Like`, `Add`, `Session`). The page shell draws nothing of its own about any platform or kind: it asks, and uses the answer.

A renderer is a match rule plus two things it draws, both from the same entry:

- **`card`** draws the entry in the timeline.
- **`page`** draws the entry on a page of its own: every entry at `/<ref>` (a post or a conversation alike). For the owner the ref can be the entry's number in the archive (`e05`, `c08`); for a visitor it is the address the entry was made public under (`publicRef`) or its alias, and the page shell treats both the same. The page reads the entry once, then picks the renderer, and the page draws from that entry without asking for more. A card of one day of a conversation opens the page at `/<ref>#<day>`.

They are separate components, so a renderer can draw them differently (an article's page, a whole conversation) and the default post card and post page share only the parts they choose to.

The built-in renderers:

| name | matches | draws |
|---|---|---|
| `weibo`, `xiaohongshu`, `plain` | their `source` globs | the default post card and post page, with their own way of drawing the words (emoji, links) |
| `session` | `kind=Session` | the conversation card and the conversation page |
| `markdown` | everything else (fallback) | the default post card and page, words as Markdown |

There is no `text` slot and no per-slot fallback. `postRenderer(name, body, match)` is the shared part: the default post card and page take a `body` (how the words are drawn) and pass it down to the quote card, the replies and the picture gallery. Reuse is ordinary code: Weibo and Xiaohongshu call the same emoji helper. A renderer that wants a different card or page writes a component of its own.

The "show more" clamp is part of the default post card (a shared component), not a framework concept.

### Limits to know

- **A visitor sees the source as it is**, so renderers match by source for everyone. The machine's other details (device, working directory, environment, session id) are in the conversation's `meta` and native id, which a visitor does not get.
- **Not decided:** how an external renderer (above) returns a card and a page.
