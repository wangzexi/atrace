import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it } from 'vitest'
import type { Entry } from '../api'
import { ChatCard, Transcript, dayTarget, stamp, workSummary } from './ChatRenderer'

const ts = '2026-12-14T16:08:00Z'
const entry: Entry = {
  source: "example",
  ref: 'd22-20261215',
  id: 'd22-20261215',
  type: 'Chat',
  actor: 'assistant-source',
  chatKind: 'ai',
  chatSelf: 'Alex',
  chatPeer: 'Assistant',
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
    expect(dayTarget([earlier, ...turns], '20261215')).toBe(turns[0])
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
    expect(html).not.toContain('Assistant')
    expect(html).not.toContain('mini-eu')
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
        content: 'Created [a.mjs](https://example.com/a.mjs).\n\n| 包 | 新 |\n|---|---|\n| tool | 1.8 |',
      id: 'd1',
      author: '',
      published: ts,
    }
    const html = renderToStaticMarkup(
      <ChatCard entry={{ ...entry, post: post as Entry['post'] }} />,
    )
    expect(html).toContain('Created a.mjs. 包 新 tool 1.8')
    expect(html).not.toContain('https://example.com')
    expect(html).not.toContain('---')
  })
})


describe('work and timing', () => {
  const turn = (text: string, kind = 'message', tools: string[] = [], time = ts, isSelf = false) =>
    ({ actorName: 'alex', isSelf, ts: time, text, kind, tools })
  it('counts each category and falls back to record count', () => {
    expect(workSummary([turn('', 'event', ['exec', 'shell', 'read', 'write', 'other'])])).toBe('运行了 2 个命令、读取了 1 个文件、修改了 1 个文件、使用了 1 个其他工具')
    expect(workSummary([turn('note'), turn('', 'event')])).toBe('2 条运行记录')
  })
  it('folds an AI run with tools and aggregates consecutive steps', () => {
    const html = renderToStaticMarkup(<Transcript ai turns={[turn('earlier'), turn('', 'event', ['exec', 'shell', 'bash', 'wait']), turn('final')]} />)
    expect(html.match(/<details/g)).toHaveLength(1)
    expect(html).toMatch(/<details[^>]*>.*earlier.*<\/details>.*final/s)
    expect(html).toContain('Shell</span><span class="chat-work-count">×4')
    const plain = renderToStaticMarkup(<Transcript ai turns={[turn('one'), turn('two')]} />)
    expect(plain).not.toContain('<details')
    const group = renderToStaticMarkup(<Transcript ai={false} turns={[turn('one'), turn('', 'event', ['read']), turn('two')]} />)
    expect(group).toMatch(/one.*<details[^>]*>.*<\/details>.*two/)
  })
  it('shows times after a pause or archive day, and only a clock today', () => {
    const now = new Date('2026-12-15T12:00:00Z')
    expect(stamp(now.toISOString(), now)).toMatch(/^\d{2}:\d{2}$/)
    const html = renderToStaticMarkup(<Transcript ai turns={[turn('a', 'message', [], '2026-12-14T15:50:00Z'), turn('b', 'message', [], '2026-12-14T16:00:00Z'), turn('c', 'message', [], '2026-12-14T16:10:00Z'), turn('d', 'message', [], '2026-12-14T16:21:00Z')]} />)
    expect(html.match(/class="chat-day"/g)).toHaveLength(2)
    expect(html).not.toContain('dateTime="2026-12-14T15:50:00Z"')
    expect(renderToStaticMarkup(<Transcript ai atStart={false} turns={[turn('a')]} />)).toContain('class="chat-day"')
  })
  it('summarizes long user messages and collapses blank lines', () => {
    const html = renderToStaticMarkup(<Transcript ai turns={[turn('hello\n\n\n\nworld' + 'x'.repeat(1400), 'message', [], ts, true)]} />)
    expect(html).toContain('展开全文')
    expect(html).toContain('hello\n\nworld')
    expect(html).not.toContain('hello\n\n\n')
  })
})
