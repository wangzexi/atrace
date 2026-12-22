import { describe, expect, it } from 'vitest'
import { entryOf, type Item, type Rec } from './adapt'

const me = { name: 'Alex', self: true, person: 1 }
const base = { ref: 'abcd1234', alias: null }
const rec = (fields: Partial<Rec> & Pick<Rec, 'type' | 'id'>): Rec => ({ source: 'weibo', ...fields })
const message = (id: string, ref: string | null, text: string | null, tools: string[] = [], author: Item['author'] = me): Item => ({
  ref: id, alias: null, author, record: rec({ type: 'message', id, ref, text, tools, ts: 1000 + id.length }),
})

describe('what a record becomes on the page', () => {
  it('a post is an original with its words, address and pictures', () => {
    const item: Item = {
      ...base, author: me,
      record: rec({ type: 'post', id: '1', author: 'a', text: 'hello', title: null, url: 'https://x.test/1', ts: 5, files: [
        { kind: 'image', sha256: 'aa', original_url: 'https://x.test/a.jpg', name: null, still_sha256: null },
        { kind: 'video', sha256: 'bb', original_url: null, name: null, still_sha256: 'cc' },
      ] }),
    }
    const entry = entryOf(item, false)
    expect(entry.type).toBe('Create')
    expect(entry.public).toBe(true)
    expect(entry.post?.content).toBe('hello')
    expect(entry.post?.images).toEqual(['/files/aa', '/files/cc'])
    expect(entry.post?.livePhotos).toEqual({ '/files/cc': '/files/bb' })
  })

  it('a repost quotes what it points at, a comment answers it, a like shows it', () => {
    const target = { ref: null, author: { name: 'Bo', self: false }, record: rec({ type: 'post', id: 'q', text: 'original' }) }
    const of = (type: string, text: string | null) => entryOf({ ...base, author: me, target, record: rec({ type, id: 'r', ref: 'q', text, ts: 1 }) }, true)
    expect(of('repost', 'look').quote?.content).toBe('original')
    expect(of('repost', 'look').post?.content).toBe('look')
    expect(of('comment', 'yes').replyTo?.content).toBe('original')
    expect(of('like', null).type).toBe('Like')
    expect(of('like', null).post?.content).toBe('original')
    expect(of('bookmark', null).type).toBe('Add')
  })

  it('the owner manages, a visitor does not; an emptied record is gone', () => {
    const item: Item = { ...base, state: 'private', author: null, record: { type: 'post', source: 'weibo', id: '1' } }
    expect(entryOf(item, true)).toMatchObject({ canManage: true, public: false, gone: true })
    expect(entryOf({ ...item, state: undefined }, false)).toMatchObject({ canManage: false, public: true })
  })

  it('a card of one day of a session has its own key, the whole page has the messages', () => {
    const session = rec({ type: 'session', id: 's', title: 'Chat', head: 'm2', ts: 1, meta: { platform: 'P', cwd: '/w', device: 'd', environment: null } })
    const card = entryOf({ ...base, author: null, record: session, day: '20260101', count: 3, latest: 'bye' }, true)
    expect(card).toMatchObject({ type: 'Session', ref: 'abcd1234-20260101', day: '20260101', messageCount: 3, url: '/abcd1234' })
    expect(card.post?.content).toBe('bye')
    const page = entryOf({ ...base, author: null, record: session, messages: [message('m1', null, 'hi'), message('m2', 'm1', 'hello', [], { name: 'Bot', self: false })] }, true)
    expect(page.replies?.map((m) => [m.isSelf, m.content])).toEqual([[true, 'hi'], [false, 'hello']])
    expect(page.chatSelf).toBe('Alex')
    expect(page.meta?.cwd).toBe('/w')
  })

  it('a message with tools and no words is an event', () => {
    const session = rec({ type: 'session', id: 's', title: 'Chat', head: null, ts: 1 })
    const page = entryOf({ ...base, author: null, record: session, messages: [message('m1', null, null, ['bash'])] }, true)
    expect(page.replies?.[0]).toMatchObject({ kind: 'event', tools: ['bash'] })
  })

  it('only the branch the conversation ended on is shown, unless all are asked for', () => {
    const session = rec({ type: 'session', id: 's', title: 'Chat', head: 'c', ts: 1 })
    const messages = [message('a', null, 'root'), message('b', 'a', 'old branch'), message('c', 'a', 'new branch')]
    const page = (all: boolean) => entryOf({ ...base, author: null, record: session, messages }, true, all)
    expect(page(false).replies?.map((m) => m.content)).toEqual(['root', 'new branch'])
    expect(page(false).hasMultipleBranches).toBe(true)
    expect(page(true).replies).toHaveLength(3)
  })

  it('a reply in a thread names whom it answers', () => {
    const post: Item = {
      ...base, author: me, record: rec({ type: 'post', id: 'p', text: 'x', ts: 1 }),
      replies: [
        { ref: 'r1', alias: null, author: { name: 'Bo', self: false }, record: rec({ type: 'comment', id: 'c1', ref: 'p', text: 'one', ts: 2 }) },
        { ref: 'r2', alias: null, author: me, record: rec({ type: 'comment', id: 'c2', ref: 'c1', text: 'two', ts: 3 }) },
      ],
    }
    const replies = entryOf(post, true).replies ?? []
    expect(replies.map((r) => r.replyTo)).toEqual([undefined, 'Bo'])
  })
})
