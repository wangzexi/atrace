// The page's own words for what it draws, and the requests to the server (docs/view.md); adapt.ts turns the answers into them.
import { entryOf, type Item } from './adapt'

export type Visibility = 'all' | 'public' | 'private'

export interface Reply {
  isSelf?: boolean
  kind?: string
  tools?: string[]
  author: string
  // The owner gets the account behind a name, to open the person it belongs to.
  authorId?: string
  published: string
  content: string
  images?: string[]
  // For the owner: the comment's name, and whether a re-check found it deleted on its platform.
  id?: string
  gone?: boolean
  // Named by its ref for the owner's edits. The owner's own reply also has its entry, and whether it is public.
  ref?: string
  publicRef?: string
  canManage?: boolean
  public?: boolean
  // Who a reply inside a thread answers; absent for a comment on the post itself.
  replyTo?: string
}

// A post and its neutral fields.
export interface Post {
  id: string
  author: string
  authorId?: string
  title: string
  content: string
  published: string
  url: string
  // The post this one answers, by ID; set even when that post was never collected.
  inReplyTo?: string
  images: string[] | null
  videos: string[] | null
  livePhotos?: Record<string, string>
  // The archive's copy of each picture it holds, by the picture's original address.
  attachments?: Record<string, string>
}

export interface Entry {
  source: string
  messageCount?: number
  // The card of one day of a conversation (YYYYMMDD): its page opens at that day.
  day?: string
  chatSelf?: string
  // A conversation page's extras: its messages are the replies; the data source's own words about it (meta).
  hasMultipleBranches?: boolean
  createdAt?: string
  updatedAt?: string
  meta?: { platform?: string; device?: string; cwd?: string; environment?: unknown }
  canManage?: boolean
  ref: string
  gone: boolean
  dropped: boolean
  public: boolean
  alias: string
  // The address the entry has for everyone once it is public; the ref is its number in the archive, for the owner.
  publicRef?: string
  // The post the entry is about; for a repost, the repost's own ID.
  id: string
  type: 'Session' | 'Create' | 'Announce' | 'Like' | 'Add'
  actor: string
  actorId?: string
  url: string
  published: string
  observed: string
  // The owner's own words, when the entry has any; quote is another post shown as a card; replyTo is the post answered.
  post: Post | null
  quote: Post | null
  replyTo: Post | null
  replies: Reply[] | null
}

export interface Page {
  entries: Entry[]
  next: string
  more: boolean
  owner: boolean
}

export type Kind = 'Session' | 'Create' | 'Reply' | 'Announce' | 'Like' | 'Add'

export const KINDS: { kind: Kind; label: string }[] = [
  { kind: 'Create', label: '原创' },
  { kind: 'Reply', label: '回复' },
  { kind: 'Announce', label: '转发' },
  { kind: 'Like', label: '点赞' },
  { kind: 'Add', label: '收藏' },
  { kind: 'Session', label: '会话' },
]

// What a failed page of the timeline says. It is not shown: the list stops asking for more until the button is pressed,
// and the button is the way to try again.
export const LOAD_FAILED = 'load failed'

// Whether the server knows this browser as the owner. Nothing is drawn before it is known, because what an entry
// offers the owner follows from it.
let signedIn = false
interface Site {
  title: string
  footer: string
  owner: boolean
}
let known: Promise<Site | null> | null = null
export function setSignedIn(value: boolean) {
  signedIn = value
  known = null
}
// The site's own words and who is reading, asked once.
export function siteInfo(): Promise<Site | null> {
  return (known ??= fetchSite())
}

const KIND_TYPES: Record<Kind, string> = {
  Create: 'post,quote',
  Reply: 'comment',
  Announce: 'repost',
  Like: 'like',
  Add: 'bookmark',
  Session: 'session',
}

// The ref a card edits: the card of one day of a conversation is the conversation's.
const itemRef = (ref: string) => ref.replace(/-\d{8}$/, '')

// One page of the timeline. The server does the searching, page by page, over everything stored:
// text is looked for in the words, the title, the author and what the entry points at; regex reads it as a
// regular expression. person is whose timeline it is, 0 for the public one.
export async function fetchEntries(
  after: string,
  kinds: Kind[],
  text = '',
  regex = false,
  person = 0,
  visibility: Visibility = 'all',
  signal?: AbortSignal,
): Promise<Page> {
  await siteInfo()
  const params = new URLSearchParams({ types: kinds.map((kind) => KIND_TYPES[kind]).join(',') })
  if (after) params.set('after', after)
  if (text) params.set('q', text)
  if (text && regex) params.set('regex', '1')
  if (person) params.set('person', String(person))
  if (visibility !== 'all') params.set('state', visibility)
  const response = await fetch(`/api/timeline?${params}`, { signal })
  if (response.status === 400 && regex) throw new Error('正则表达式不正确。')
  if (!response.ok) throw new Error(LOAD_FAILED)
  const page: { items: Item[]; next: string | null } = await response.json()
  const owner = signedIn
  return { entries: page.items.map((item) => entryOf(item, owner)), next: page.next ?? '', more: page.next !== null, owner }
}

// A person is the owner's note on who is who: a name and the accounts, on any platform, that are theirs.
// The first one is the public timeline.
export interface Person {
  id: number
  name: string
  owner: boolean
  accounts: { id: string; name: string }[]
}

async function ownerFetch(path: string, init?: RequestInit): Promise<Response> {
  const response = await fetch(path, init)
  if (response.status === 401) throw new Unauthorized()
  if (!response.ok)
    throw new Error(response.status === 400 ? '这个改动不被接受。' : '操作失败，请重试。')
  return response
}

const json = (method: string, body: unknown): RequestInit => ({
  method,
  headers: { 'Content-Type': 'application/json' },
  body: JSON.stringify(body),
})

// An account is written "source/id" on this page; the server wants the two apart.
const accountOf = (account: string) => {
  const slash = account.indexOf('/')
  return { source: account.slice(0, slash), id: account.slice(slash + 1) }
}
const accountName = (a: { source: string; id: string; name: string }) => ({ id: `${a.source}/${a.id}`, name: a.name })

// The people in order, and the accounts the data sources wrote that belong to nobody yet.
export interface People {
  people: Person[]
  offered: { id: string; name: string }[]
}

export async function fetchPeople(): Promise<People> {
  const body = await (await ownerFetch('/admin/people')).json()
  return {
    people: body.people.map((p: { id: number; name: string; accounts: { source: string; id: string; name: string }[] }) => ({
      id: p.id,
      name: p.name,
      owner: false,
      accounts: p.accounts.map(accountName),
    })),
    offered: body.offered.map(accountName),
  }
}

export async function createPerson(name: string, accounts: string[]): Promise<number> {
  return (await (await ownerFetch('/admin/people', json('POST', { name, accounts: accounts.map(accountOf) }))).json()).id
}

export async function updatePerson(id: number, name: string, accounts: string[]): Promise<void> {
  await ownerFetch(`/admin/people/${id}`, json('PUT', { name, accounts: accounts.map(accountOf) }))
}

export async function deletePerson(id: number): Promise<void> {
  await ownerFetch(`/admin/people/${id}`, { method: 'DELETE' })
}

export async function orderPeople(people: number[]): Promise<void> {
  await ownerFetch('/admin/people/order', json('PUT', { people }))
}

// A data source as the archive knows it: how many records it has written, and when it last wrote.
export interface Source {
  name: string
  entries: number
  lastObserved: string
  online: boolean
}

export async function fetchSources(): Promise<Source[]> {
  const body = await (await ownerFetch('/admin/sources')).json()
  return body.sources.map((s: { name: string; records: number; last_received_at: number }) => ({
    name: s.name,
    entries: s.records,
    lastObserved: new Date(s.last_received_at).toISOString(),
    online: false,
  }))
}

// Taking an entry away is soft: it is hidden from every reader and can be restored.
export async function setHidden(ref: string, hidden: boolean): Promise<boolean> {
  return (await setState(ref, hidden ? 'deleted' : 'private')) !== null
}

// Entries are private until made public. A public repost, comment, like or bookmark shows what it points at
// without making that public. The ref and address do not change.
export async function setPublic(ref: string, value: boolean): Promise<{ also: string[]; ref: string } | null> {
  if ((await setState(ref, value ? 'public' : 'private')) === null) return null
  return { also: [], ref: '' }
}

async function setState(ref: string, state: 'private' | 'public' | 'deleted'): Promise<true | null> {
  const response = await fetch(`/admin/items/${itemRef(ref)}`, json('PATCH', { state }))
  if (response.status === 401) throw new Unauthorized()
  if (!response.ok) throw new Error('操作失败，请重试。')
  return true
}

// A readable address for the entry, /<alias>; an empty alias takes it away.
export async function setAlias(ref: string, alias: string): Promise<void> {
  const response = await fetch(`/admin/items/${itemRef(ref)}/alias`, json('PUT', { alias: alias || null }))
  if (response.ok) return
  const body = await response.json().catch(() => null)
  throw new Error(
    response.status === 409 ? '这个链接已被别的条目用了。' : response.status === 400 && body?.errors?.[0] ? RULES : '操作失败，请重试。',
  )
}

export const RULES =
  '链接要 3 到 40 个小写字母、数字或连字符，不能以连字符开头或结尾，也不能是 8 位字母数字或网站自己用的名字。'

// An entry is read by its ref or alias, with the page's own parameters (the part of the address after ?).
export async function readEntry(ref: string, signal?: AbortSignal, search = ''): Promise<Entry> {
  await siteInfo()
  const response = await fetch(`/api/items/${encodeURIComponent(itemRef(ref))}`, { signal })
  if (!response.ok) throw new Error('加载失败。')
  const item: Item = await response.json()
  return entryOf(item, signedIn, new URLSearchParams(search).get('branches') === 'true')
}

// Who is reading, and the site's own words.
async function fetchSite(): Promise<Site | null> {
  const response = await fetch('/api/site').catch(() => null)
  if (!response?.ok) return null
  const site = await response.json()
  signedIn = site.owner
  return site
}

// Logging in takes the owner's token.
export async function logIn(token: string): Promise<boolean> {
  const response = await fetch('/admin/login', json('POST', { token }))
  setSignedIn(response.ok)
  return response.ok
}

// Thrown when the viewer is not the owner.
export class Unauthorized extends Error {}
