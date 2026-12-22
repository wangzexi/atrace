// The view's answers (docs/view.md) as the cards and pages draw them. The server says what was collected; this says
// how each kind of record becomes an entry of the page: a post is an original, a repost quotes, a session is a chat.
import type { Entry, Post, Reply } from './api'

// What the server sends: a record with its author, what it points at, and what hangs from it.
interface Author {
  name: string
  self: boolean
  person?: number | null
}
export interface Rec {
  type: string
  source: string
  id: string
  author?: string
  text?: string | null
  title?: string | null
  url?: string | null
  ref?: string | null
  files?: { kind: string; sha256: string | null; original_url: string | null; name: string | null; still_sha256: string | null }[]
  ts?: number | null
  head?: string | null
  tools?: string[]
  meta?: { platform: string | null; cwd: string | null; device: string | null; environment: string | null }
}
export interface Item {
  ref: string
  alias: string | null
  record: Rec
  author: Author | null
  state?: 'private' | 'public' | 'deleted'
  target?: Target | null
  replies?: Item[]
  messages?: Item[]
  day?: string
  count?: number
  latest?: string
}
interface Target {
  ref: string | null
  record: Rec
  author: Author | null
  target?: Target | null
}

const iso = (ts: number | null | undefined) => (ts ? new Date(ts).toISOString() : '')
const gone = (r: Rec) => Object.keys(r).length === 3
const fileUrl = (hash: string | null, original: string | null) => (hash ? `/files/${hash}` : (original ?? ''))

// The pictures and videos of a record, as addresses.
function media(r: Rec): Pick<Post, 'images' | 'videos' | 'livePhotos'> {
  const images: string[] = []
  const videos: string[] = []
  const livePhotos: Record<string, string> = {}
  for (const file of r.files ?? []) {
    const src = fileUrl(file.sha256, file.original_url)
    if (file.kind === 'video') {
      if (file.still_sha256) {
        const still = `/files/${file.still_sha256}`
        images.push(still)
        livePhotos[still] = src
      } else videos.push(src)
    } else images.push(src)
  }
  return { images: images.length ? images : null, videos: videos.length ? videos : null, livePhotos }
}

function postOf(r: Rec, author: Author | null, inReplyTo?: string): Post {
  return {
    id: r.id,
    author: author?.name ?? '',
    authorId: author?.person != null ? String(author.person) : undefined,
    title: r.title ?? '',
    content: r.text ?? '',
    published: iso(r.ts),
    url: r.url ?? '',
    inReplyTo,
    ...media(r),
  }
}

function replyOf(item: Item, owner: boolean, names: Map<string, string>, post: string): Reply {
  const r = item.record
  const parent = r.ref && r.ref !== post ? names.get(r.ref) : undefined
  return {
    isSelf: item.author?.self ?? false,
    kind: r.type === 'message' && !r.text && (r.tools ?? []).length > 0 ? 'event' : 'message',
    tools: r.tools ?? [],
    author: item.author?.name ?? '',
    authorId: item.author?.person != null ? String(item.author.person) : undefined,
    published: iso(r.ts),
    content: r.text ?? '',
    images: media(r).images ?? undefined,
    id: r.id,
    gone: gone(r),
    ref: item.ref,
    publicRef: item.alias ?? item.ref,
    canManage: owner,
    public: item.state === 'public',
    replyTo: parent,
  }
}

// The messages of the branch the conversation ended on; all of them when the owner asks, or when there is one.
function branch(messages: Item[], head: string | null | undefined, all: boolean): { shown: Item[]; many: boolean } {
  if (!head) return { shown: messages, many: false }
  const byId = new Map(messages.map((m) => [m.record.id, m]))
  const chain = new Set<string>()
  for (let id: string | null | undefined = head; id && byId.has(id) && !chain.has(id); id = byId.get(id)?.record.ref) chain.add(id)
  if (chain.size === 0 || chain.size === messages.length) return { shown: messages, many: false }
  return { shown: all ? messages : messages.filter((m) => chain.has(m.record.id)), many: true }
}

// An item of the timeline, or a page opened. branches: show every branch of a conversation.
export function entryOf(item: Item, owner: boolean, branches = false): Entry {
  const r = item.record
  const actor = item.author?.name ?? ''
  const known = new Map<string, string>()
  for (const reply of item.replies ?? []) known.set(reply.record.id, reply.author?.name ?? '')
  const base: Entry = {
    source: r.source,
    ref: item.ref,
    gone: gone(r),
    dropped: false,
    public: owner ? item.state === 'public' : true,
    alias: item.alias ?? '',
    publicRef: item.alias ?? item.ref,
    id: r.id,
    type: 'Create',
    actor,
    actorId: item.author?.person != null ? String(item.author.person) : undefined,
    url: r.url ?? '',
    published: iso(r.ts),
    observed: iso(r.ts),
    post: null,
    quote: null,
    replyTo: null,
    replies: null,
    canManage: owner,
  }
  const target = item.target ? postOf(item.target.record, item.target.author) : null
  switch (r.type) {
    case 'session': {
      const { shown, many } = branch(item.messages ?? [], r.head, branches)
      const self = (item.messages ?? []).find((m) => m.author?.self)?.author?.name
      const first = item.messages?.[0]?.record.ts
      const last = item.messages?.at(-1)?.record.ts
      const url = `/${item.alias ?? item.ref}`
      return {
        ...base,
        type: 'Session',
        ref: item.day ? `${item.ref}-${item.day}` : item.ref,
        url,
        actor: r.source,
        day: item.day,
        messageCount: item.day ? item.count : (item.messages ?? []).length,
        chatSelf: self,
        hasMultipleBranches: many,
        createdAt: iso(first),
        updatedAt: iso(last),
        meta: r.meta ? { platform: r.meta.platform ?? undefined, device: r.meta.device ?? undefined, cwd: r.meta.cwd ?? undefined, environment: r.meta.environment } : undefined,
        post: { id: r.id, author: r.source, title: r.title ?? '', content: item.latest ?? '', published: iso(r.ts), url, images: null, videos: null },
        replies: item.messages ? shown.map((m) => replyOf(m, owner, known, r.id)) : null,
      }
    }
    case 'repost':
      // A repost with words of its own reads as a post that quotes.
      return r.text ? { ...base, post: postOf(r, item.author), quote: target } : { ...base, type: 'Announce', quote: target }
    case 'like':
      return { ...base, type: 'Like', post: target, actor }
    case 'bookmark':
      return { ...base, type: 'Add', post: target, actor }
    case 'comment':
      return {
        ...base,
        post: postOf(r, item.author, r.ref ?? undefined),
        replyTo: target,
        replies: (item.replies ?? []).map((x) => replyOf(x, owner, known, r.id)),
      }
    default:
      return {
        ...base,
        post: postOf(r, item.author),
        replies: item.replies ? item.replies.map((x) => replyOf(x, owner, known, r.id)) : null,
      }
  }
}
