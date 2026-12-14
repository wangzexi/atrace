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
  chatSelf: 'Zexi',
  chatPeer: 'Assistant',
  messageCount: 2,
  published: ts,
  observed: ts,
  activityId: 0,
  public: false,
  gone: false,
  dropped: false,
  alias: '',
  url: '/chats/22',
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
  it('previews the exchange without environment records or tools', () => {
    const html = renderToStaticMarkup(<ChatCard entry={entry} />)
    expect(html).toContain('看看这个网页')
    expect(html).toContain('已检查')
    expect(html).toContain('2 条消息')
    expect(html).toMatch(
      /<strong>Zexi<\/strong>.*<svg.*<strong>Codex<\/strong>.*<time class="entry-when"/,
    )
    expect(html).not.toContain('mini-eu')
    expect(html).not.toContain('secret cwd')
    expect(html).not.toContain('exec')
  })
  it('prefers reported participant names over the source identifier', () => {
    const html = renderToStaticMarkup(
      <ChatCard entry={{ ...entry, chatSelf: 'Alex', chatPeer: 'Nova', actor: 'lab-01' }} />,
    )
    expect(html).toContain('<strong>Alex</strong>')
    expect(html).toContain('<strong>Nova</strong>')
    expect(html).not.toContain('lab-01')
  })
  it('keeps context and grouped tools collapsed, and renders safe Markdown for AI replies', () => {
    const html = renderToStaticMarkup(<Transcript turns={turns} ai />)
    expect(html).toContain('secret cwd')
    expect(html).toContain('2 次工具调用')
    expect(html.match(/<details/g)).toHaveLength(2)
    expect(html).not.toContain(' open=')
    expect(html).toContain('<strong>已检查</strong>')
    expect(html).not.toContain('<script>')
    expect(html).not.toContain('<img')
    expect(html).not.toContain('查看完整对话')
  })
  it('uses accessible roles without visible AI speaker prefixes in previews and details', () => {
    for (const detail of [false, true]) {
      const html = renderToStaticMarkup(
        detail ? <Transcript turns={turns} ai /> : <ChatCard entry={entry} />,
      )
      expect(html).toContain('aria-label="我"')
      expect(html).toContain('aria-label="助手"')
      expect(html).not.toMatch(/>(我|助手)</)
    }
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
