import { formatWhen } from '../Timeline/ActivityCard/time'
import { memo } from 'react'
import { ArrowUpRight, MessagesCircle } from 'lucide-react'
import type { ConversationDetail, Entry } from '../api'
import { renderChatMarkdown } from '../Timeline/ActivityCard/Content/markdown'

type Turn = ConversationDetail['turns'][number]
const date = new Intl.DateTimeFormat('zh-CN', {
  year: 'numeric',
  month: 'long',
  day: 'numeric',
})
const clock = new Intl.DateTimeFormat('zh-CN', {
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
})
export function peerLabel(source: string, kind?: string, peer?: string) {
  if (peer && peer !== source && !/^assistant$/i.test(peer)) return peer
  if (kind !== 'ai') return '对话'
  // Legacy imports used a generic Assistant account. Never display the device suffix.
  if (/^codex(?:-|$)/i.test(source)) return 'Codex'
  if (/^pi(?:-|$)/i.test(source)) return 'Pi'
  return 'AI'
}

function speaker(turn: Turn) {
  if (turn.isSelf) return '我'
  return turn.actorName === 'Assistant' ? '助手' : turn.actorName || '对方'
}

// Recognize only known machine envelopes. Keep the original text available on demand.
function context(turn: Turn) {
  return (
    /^<(environment_context|permissions instructions|user_instructions|system-reminder)>[\s\S]*<\/\1>$/.test(
      turn.text.trim(),
    ) || turn.text.startsWith('The following is the Codex agent history whose')
  )
}
function excerpt(text: string) {
  return text
    .replace(/^In `?\/(?:Users|home)\/[^\n,]+`?(?: \(branch [^)]+\))?,\s*/i, '')
    .replace(/^#{1,6}\s+/gm, '')
    .replace(/\*\*|__|`/g, '')
    .replace(/\s+/g, ' ')
    .trim()
}

type Group = { type: 'context' | 'events' | 'message'; items: Turn[] }
function groupTurns(turns: Turn[]) {
  const groups: Group[] = []
  for (const t of turns) {
    const type = context(t) ? 'context' : t.kind === 'event' ? 'events' : 'message'
    const prev = groups.at(-1)
    if (
      type !== 'message' &&
      prev?.type === type &&
      date.format(new Date(prev.items[0].ts)) === date.format(new Date(t.ts))
    )
      prev.items.push(t)
    else groups.push({ type, items: [t] })
  }
  return groups
}

const Message = memo(function Message({ turn, ai }: { turn: Turn; ai: boolean }) {
  const markdown = ai && !turn.isSelf
  const body = markdown ? (
    <div className="entry-md" dangerouslySetInnerHTML={{ __html: renderChatMarkdown(turn.text) }} />
  ) : (
    <div className="chat-plain">{turn.text}</div>
  )
  return (
    <article
      className="chat-turn"
      data-self={turn.isSelf}
      data-ai={ai}
      aria-label={ai ? speaker(turn) : undefined}
    >
      {!ai && (
        <div className="chat-byline">
          <strong>{speaker(turn)}</strong>
          <time dateTime={turn.ts}>{clock.format(new Date(turn.ts))}</time>
        </div>
      )}
      {turn.text.length > 1400 && turn.isSelf ? (
        <details className="chat-long">
          <summary>
            <span>{excerpt(turn.text).slice(0, 125)}… </span>
            <span>展开全文</span>
            <span>收起全文</span>
          </summary>
          {body}
        </details>
      ) : (
        body
      )}
      {ai && (
        <time className="chat-time" dateTime={turn.ts}>
          {clock.format(new Date(turn.ts))}
        </time>
      )}
    </article>
  )
})

export function Transcript({
  turns,
  ai,
  showDate = false,
}: {
  turns: Turn[]
  ai: boolean
  showDate?: boolean
}) {
  let day = ''
  return (
    <div className="chat-turns">
      {groupTurns(turns).map(({ items, type }, i) => {
        const t = items[0]
        const next = date.format(new Date(t.ts))
        const divider = day !== next && (!!day || showDate)
        day = next
        const tools = items.flatMap((item) => item.tools)
        return (
          <div key={i}>
            {divider && <div className="chat-day">{day}</div>}
            {type === 'message' ? (
              <Message turn={t} ai={ai} />
            ) : (
              <details className="chat-context">
                <summary>
                  {type === 'context'
                    ? '运行环境与上下文'
                    : tools.length
                      ? `${tools.length} 次工具调用 · ${[...new Set(tools)].slice(0, 3).join('、')}`
                      : `${items.length} 条运行记录`}
                </summary>
                {items.map((item, k) => (
                  <div key={k}>
                    <time dateTime={item.ts}>{clock.format(new Date(item.ts))}</time>{' '}
                    {item.tools.join(' · ')}
                    {item.text && <pre>{item.text}</pre>}
                  </div>
                ))}
              </details>
            )}
          </div>
        )
      })}
    </div>
  )
}

export function ChatCard({
  entry,
  detail,
  onOpen,
  onNavigate,
}: {
  entry: Entry
  detail?: boolean
  onOpen?: (entry: Entry) => void
  onNavigate?: (to: string) => void
}) {
  const turns = (entry.replies ?? []).map((t) => ({
    actorName: t.author,
    isSelf: !!t.isSelf,
    ts: t.published,
    text: t.content,
    kind: t.kind ?? 'message',
    tools: t.tools ?? [],
  }))
  const messages = turns.filter((t) => t.kind !== 'event' && !context(t) && t.text.trim())
  const first = messages.find((t) => t.isSelf) ?? messages[0]
  const answer =
    first && messages.slice(messages.indexOf(first) + 1).find((t) => t.isSelf !== first.isSelf)
  const title = entry.post?.title
  const label = peerLabel(entry.actor, entry.chatKind, entry.chatPeer)
  return (
    <article
      className={detail ? 'entry entry--detail chat-card' : 'entry entry--link chat-card'}
      data-ai={entry.chatKind === 'ai'}
      id={entry.id}
      data-ref={entry.ref}
      onClick={(e) => {
        if (
          onOpen &&
          !window.getSelection()?.toString() &&
          !(e.target as HTMLElement).closest('a,button,summary')
        )
          onOpen(entry)
      }}
    >
      <div className="entry-rest">
        <div className="entry-head chat-heading">
          <strong>{entry.chatSelf || '我'}</strong>
          <MessagesCircle size={17} strokeWidth={2} aria-label="对话" role="img" />
          <strong>{label}</strong>
          <time className="entry-when" dateTime={entry.published}>
            {formatWhen(entry.published)}
          </time>
        </div>
        {title && title !== entry.actor && title !== label && (
          <div className="chat-title">{title}</div>
        )}
        {detail ? (
          <>
            <a
              className="chat-link"
              href={entry.url}
              onClick={(e) => {
                if (!onNavigate || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return
                e.preventDefault()
                onNavigate(e.currentTarget.pathname)
              }}
            >
              查看完整对话 <ArrowUpRight size={14} />
            </a>
            <Transcript turns={turns} ai={entry.chatKind === 'ai'} />
          </>
        ) : (
          <>
            <div className="chat-preview">
              {first ? (
                <>
                  {[first, answer].map(
                    (t, index) =>
                      t && (
                        <div
                          key={index}
                          data-self={t.isSelf}
                          aria-label={entry.chatKind === 'ai' ? speaker(t) : undefined}
                        >
                          {entry.chatKind !== 'ai' && <span>{speaker(t)}</span>}
                          <div>{excerpt(t.text)}</div>
                        </div>
                      ),
                  )}
                </>
              ) : (
                <div>
                  {entry.post?.content && !entry.post.content.startsWith('<environment_context>')
                    ? excerpt(entry.post.content).slice(0, 130)
                    : '查看运行记录'}
                </div>
              )}
            </div>
            <a
              className="chat-count"
              href={'/' + entry.ref}
              onClick={(e) => {
                if (!onOpen || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return
                e.preventDefault()
                onOpen(entry)
              }}
            >
              {entry.messageCount ? `${entry.messageCount} 条消息` : '查看当天记录'} ›
            </a>
          </>
        )}
      </div>
    </article>
  )
}
