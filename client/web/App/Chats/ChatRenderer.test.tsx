import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it } from 'vitest'
import type { Entry } from '../api'
import { ChatCard, Transcript, dayTarget } from './ChatRenderer'

const ts = '2026-12-14T16:08:00Z'
const entry: Entry = {
  ref: 'd22-20261215',
  id: 'd22-20261215',
  type: 'Chat',
  actor: 'codex-mini-eu',
  chatKind: 'ai',
  chatSelf: 'Alex',
  chatPeer: 'Codex',
  messageCount: 2,
  published: ts,
  observed: ts,
  activityId: 0,
  public: false,
  gone: false,
  dropped: false,
  alias: '',
  url: '/c22',
  post: null,
  quote: null,
  replyTo: null,
  replies: [
    {
      author: 'Me',
      isSelf: true,
      published: ts,
      content: '<environment_context>secret cwd</environment_context>',
    },
    { author: 'Me', isSelf: true, published: ts, content: '看看这个网页' },
    { author: 'Assistant', published: ts, kind: 'event', tools: ['exec'], content: '' },
    { author: 'Assistant', published: ts, kind: 'event', tools: ['read'], content: '' },
    {
      author: 'Assistant',
      published: ts,
      content: '**已检查** <script>alert(1)</script> ![图](https://example.com/image.png)',
    },
  ],
}
const turns = (entry.replies ?? []).map((t) => ({
  actorName: t.author,
  isSelf: !!t.isSelf,
  ts: t.published,
  text: t.content,
  kind: t.kind ?? 'message',
  tools: t.tools ?? [],
}))
describe('conversation rendering', () => {
  it('locates the first readable turn at the archive day boundary', () => {
    const earlier = { ...turns[1], ts: '2026-12-14T15:59:59Z' }
    expect(dayTarget([earlier, ...turns], '20261215')).toBe(turns[1])
    expect(dayTarget([earlier, ...turns], '20261214')).toBe(earlier)
    expect(dayTarget([turns[2]], '20261215')).toBe(turns[2])
    expect(dayTarget(turns, '20261213')).toBeUndefined()
  })
  it('shows a conversation as a verb and a card of the title, the latest thing said and when', () => {
    const named = {
      ...entry,
      post: {
        title: '看网页',
        content: '已检查',
        id: 'd22',
        author: '',
        published: ts,
      } as Entry['post'],
    }
    const html = renderToStaticMarkup(<ChatCard entry={named} />)
    expect(html).toContain('<p class="chat-card-title">看网页</p>')
    expect(html).toContain('已检查')
    expect(html).not.toContain('看看这个网页')
    expect(html).toMatch(/<strong>Alex<\/strong>.*<svg.*对话.*chat-card-when"[^>]*>12月/)
    expect(html).not.toContain('class="entry-when"')
    expect(html).not.toContain('条消息')
    expect(html).not.toContain('Codex')
    expect(html).not.toContain('mini-eu')
    expect(html).not.toContain('secret cwd')
    expect(html).not.toContain('exec')
  })
  it('does not say a title made from the first words twice', () => {
    const html = renderToStaticMarkup(
      <ChatCard
        entry={{
          ...entry,
          post: { title: '已检查…' } as Entry['post'],
          replies: entry.replies?.slice(-1) ?? null,
        }}
      />,
    )
    expect(html).toContain('chat-card-title')
    expect(html.match(/已检查/g)).toHaveLength(1)
    expect(html).not.toContain('chat-topic')
    expect(html).toContain('chat-card-when')
  })
  it('keeps run context out of the page, the work folded into one line, and renders safe Markdown for AI replies', () => {
    const html = renderToStaticMarkup(<Transcript turns={turns} ai />)
    expect(html).not.toContain('secret cwd')
    expect(html).toContain('运行了 1 个命令、读取了 1 个文件')
    expect(html.match(/<details/g)).toHaveLength(1)
    expect(html).not.toContain(' open=')
    expect(html).toContain('<strong>已检查</strong>')
    expect(html).not.toContain('<script>')
    expect(html).not.toContain('<img')
    expect(html).not.toContain('查看完整对话')
  })
  it('uses accessible roles without visible AI speaker prefixes in the conversation', () => {
    const html = renderToStaticMarkup(<Transcript turns={turns} ai />)
    expect(html).toContain('aria-label="我"')
    expect(html).toContain('aria-label="助手"')
    expect(html).not.toMatch(/>(我|助手)</)
  })
  it('preserves ordinary messages as plain text with their actual author', () => {
    const html = renderToStaticMarkup(
      <Transcript
        ai={false}
        turns={[
          { actorName: '小李', ts, text: '**原话**', kind: 'message', tools: [], isSelf: false },
        ]}
      />,
    )
    expect(html).toContain('小李')
    expect(html).toContain('**原话**')
  })
})

describe('card excerpt', () => {
  it('leaves Markdown links, tables and fences out of the line', () => {
    const post = {
      title: '',
      content: 'Created [a.mjs](/Users/x/a.mjs).\n\n| 包 | 新 |\n|---|---|\n| pi | 1.8 |',
      id: 'd1',
      author: '',
      published: ts,
    }
    const html = renderToStaticMarkup(
      <ChatCard entry={{ ...entry, post: post as Entry['post'] }} />,
    )
    expect(html).toContain('Created a.mjs. 包 新 pi 1.8')
    expect(html).not.toContain('/Users/x')
    expect(html).not.toContain('---')
  })
})
