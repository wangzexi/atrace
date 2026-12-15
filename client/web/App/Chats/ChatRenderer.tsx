import { formatWhen } from '../Timeline/ActivityCard/time'
import { memo } from 'react'
import {
  type LucideIcon,
  ChevronDown,
  ListCollapse,
  Pencil,
  SquareTerminal,
  Eye,
  Wrench,
} from 'lucide-react'
import type { ConversationDetail, Entry } from '../api'
import Verb from '../Timeline/ActivityCard/Verb'
import { renderChatMarkdown } from '../Timeline/ActivityCard/Content/markdown'

type Turn = ConversationDetail['turns'][number]
const date = new Intl.DateTimeFormat('zh-CN', {
  year: 'numeric',
  month: 'long',
  day: 'numeric',
})
const full = new Intl.DateTimeFormat('zh-CN', {
  year: 'numeric',
  month: 'long',
  day: 'numeric',
  hour: '2-digit',
  minute: '2-digit',
  second: '2-digit',
  hourCycle: 'h23',
})
// As in a chat app, the time is said once for a stretch of talk, not under every message: when a
// pause of ten minutes or a new day comes before it. Today has the clock only, this year no year.
const PAUSE = 10 * 60 * 1000
export function stamp(ts: string, now = new Date()) {
  const at = new Date(ts)
  const clockText = clock.format(at)
  if (date.format(at) === date.format(now)) return clockText
  if (at.getFullYear() === now.getFullYear())
    return `${at.getMonth() + 1}月${at.getDate()}日 ${clockText}`
  return `${date.format(at)} ${clockText}`
}
const clock = new Intl.DateTimeFormat('zh-CN', {
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
})

// The rows of the info card: what the data source said about where the conversation ran.
export function sourceInfo(meta: ConversationDetail['container']['meta']): [string, string][] {
  const platform = /^codex$/i.test(meta.platform ?? '')
    ? 'Codex'
    : /^pi$/i.test(meta.platform ?? '')
      ? 'Pi'
      : meta.platform
  return [
    ['平台', platform],
    ['设备', meta.device],
    ['工作目录', meta.cwd],
  ].filter((row): row is [string, string] => !!row[1])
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
export const isContext = context
function excerpt(text: string) {
  return text
    .replace(/^In `?\/(?:Users|home)\/[^\n,]+`?(?: \(branch [^)]+\))?,\s*/i, '')
    .replace(/^#{1,6}\s+/gm, '')
    .replace(/\[([^\]]*)\]\([^)]*\)/g, '$1')
    .replace(/^\s*\|?[-:| ]{3,}\|?\s*$/gm, '')
    .replace(/\s*\|\s*/g, ' ')
    .replace(/\*\*|__|`/g, '')
    .replace(/\s+/g, ' ')
    .trim()
}

// The day in a timeline ref follows the archive's UTC+8 boundary, even when the viewer travels.
export function archiveDay(ts: string) {
  return new Date(Date.parse(ts) + 8 * 3600000).toISOString().slice(0, 10).replaceAll('-', '')
}

export function dayTarget(turns: Turn[], day?: string) {
  if (!day) return undefined
  const matching = turns.filter((t) => archiveDay(t.ts) === day)
  return matching.find((t) => t.kind !== 'event' && !context(t) && t.text.trim()) ?? matching[0]
}

// What a turn of work did, counted from the tool names: commands run, files read, files written.
const COMMANDS = new Set(['bash', 'exec', 'shell', 'codemode', 'wait'])
const READS = new Set(['read', 'view', 'cat'])
const WRITES = new Set(['edit', 'write', 'apply_patch', 'patch'])
function toolRow(name: string) {
  const tool = name.toLowerCase()
  if (COMMANDS.has(tool)) return { Icon: SquareTerminal, label: 'Shell' }
  if (READS.has(tool)) return { Icon: Eye, label: 'Read' }
  if (WRITES.has(tool)) return { Icon: Pencil, label: 'Edit' }
  return { Icon: Wrench, label: name }
}
// The steps of a stretch of work in order: a narration, or a kind of tool with how many times in a row.
function workSteps(items: Turn[]) {
  const steps: ({ note: string } | { Icon: LucideIcon; label: string; count: number })[] = []
  for (const item of items) {
    if (item.kind !== 'event') {
      steps.push({ note: item.text })
      continue
    }
    for (const name of item.tools) {
      const row = toolRow(name)
      const last = steps.at(-1)
      if (last && 'label' in last && last.label === row.label) last.count++
      else steps.push({ ...row, count: 1 })
    }
  }
  return steps
}
export function workSummary(items: Turn[]) {
  let commands = 0
  let reads = 0
  let writes = 0
  let others = 0
  for (const item of items)
    for (const name of item.tools) {
      const tool = name.toLowerCase()
      if (COMMANDS.has(tool)) commands++
      else if (READS.has(tool)) reads++
      else if (WRITES.has(tool)) writes++
      else others++
    }
  const parts = [
    commands && `运行了 ${commands} 个命令`,
    reads && `读取了 ${reads} 个文件`,
    writes && `修改了 ${writes} 个文件`,
    others && `使用了 ${others} 个其他工具`,
  ].filter(Boolean)
  return parts.length ? parts.join('、') : `${items.length} 条运行记录`
}

// A turn of the AI answers in a row: the work between the owner's words folds into one line, and
// what is said last stays open. Only the final message of a run is the answer; the ones before it
// are narration of the work.
type Group = { type: 'work' | 'message'; items: Turn[] }
function groupTurns(turns: Turn[], ai: boolean) {
  const groups: Group[] = []
  const work = (t: Turn) => {
    const prev = groups.at(-1)
    if (
      prev?.type === 'work' &&
      archiveDay(prev.items[0].ts) === archiveDay(t.ts) &&
      date.format(new Date(prev.items[0].ts)) === date.format(new Date(t.ts))
    )
      prev.items.push(t)
    else groups.push({ type: 'work', items: [t] })
  }
  let run: Turn[] = []
  const flush = () => {
    const tools = run.some((t) => t.kind === 'event')
    const last = run.map((t) => t.kind).lastIndexOf('message')
    run.forEach((t, i) => {
      const folded = t.kind === 'event' || (ai && tools && i < last)
      if (folded) work(t)
      else groups.push({ type: 'message', items: [t] })
    })
    run = []
  }
  for (const t of turns) {
    if (context(t)) continue
    if (t.isSelf) {
      flush()
      groups.push({ type: 'message', items: [t] })
    } else run.push(t)
  }
  flush()
  return groups
}

const Message = memo(function Message({ turn, ai }: { turn: Turn; ai: boolean }) {
  const markdown = ai && !turn.isSelf
  const body = markdown ? (
    <div className="entry-md" dangerouslySetInnerHTML={{ __html: renderChatMarkdown(turn.text) }} />
  ) : (
    <div className="chat-plain">{turn.text.replace(/\n[ \t]*(?:\n[ \t]*){2,}/g, '\n\n')}</div>
  )
  return (
    <article
      className="chat-turn"
      title={full.format(new Date(turn.ts))}
      data-self={turn.isSelf}
      data-ai={ai}
      aria-label={ai ? speaker(turn) : undefined}
    >
      {!ai && (
        <div className="chat-byline">
          <strong>{speaker(turn)}</strong>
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
    </article>
  )
})

export function Transcript({
  turns,
  ai,
  target,
  atStart = true,
}: {
  turns: Turn[]
  ai: boolean
  target?: Turn
  // The turns begin the conversation, whose own start time is in its head: no time before them.
  atStart?: boolean
}) {
  let before: Turn | undefined
  return (
    <div className="chat-turns">
      {groupTurns(turns, ai).map(({ items, type }, i) => {
        const t = items[0]
        const stampIt = before
          ? Date.parse(t.ts) - Date.parse(before.ts) > PAUSE ||
            archiveDay(t.ts) !== archiveDay(before.ts)
          : !atStart
        before = items.at(-1)
        return (
          <div key={i} data-chat-target={(target && items.includes(target)) || undefined}>
            {stampIt && (
              <time className="chat-day" dateTime={t.ts}>
                {stamp(t.ts)}
              </time>
            )}
            {type === 'message' ? (
              <Message turn={t} ai={ai} />
            ) : (
              <details className="chat-work">
                <summary>
                  <ListCollapse size={16} className="chat-work-list" aria-hidden="true" />
                  <ChevronDown size={16} className="chat-work-down" aria-hidden="true" />
                  <span>{workSummary(items)}</span>
                </summary>
                <div className="chat-work-body">
                  {workSteps(items).map((step, k) =>
                    'note' in step ? (
                      <div
                        className="chat-work-note entry-md"
                        key={k}
                        dangerouslySetInnerHTML={{ __html: renderChatMarkdown(step.note) }}
                      />
                    ) : (
                      <div className="chat-work-row" key={k}>
                        <step.Icon size={15} aria-hidden="true" />
                        <span>{step.label}</span>
                        {step.count > 1 && <span className="chat-work-count">×{step.count}</span>}
                      </div>
                    ),
                  )}
                </div>
              </details>
            )}
          </div>
        )
      })}
    </div>
  )
}

// A conversation in the timeline is a verb like a favorite: who did it, and a card with the other
// side and what it was about. The conversation itself opens on a click.
export function ChatCard({ entry, onOpen }: { entry: Entry; onOpen?: (entry: Entry) => void }) {
  const title = entry.post?.title ?? ''
  const latest = excerpt(entry.post?.content ?? '')
  // A title made from the first words is not said twice.
  const repeated = !!title && latest.startsWith(title.replace(/…$/, ''))
  const open = () => onOpen?.(entry)
  return (
    <article
      className="entry entry--link chat-card"
      id={entry.id}
      data-ref={entry.ref}
      onClick={(e) => {
        if (!window.getSelection()?.toString() && !(e.target as HTMLElement).closest('a,button'))
          open()
      }}
    >
      <div className="entry-rest">
        <div className="entry-head">
          <strong>{entry.chatSelf || '我'}</strong>
          <Verb action="对话" />
        </div>
        <a
          className="entry-quote"
          href={`${entry.url}#${entry.ref.split('-')[1] ?? ''}`}
          onClick={(e) => {
            if (!onOpen || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return
            e.preventDefault()
            open()
          }}
        >
          {title && <p className="chat-card-title">{title}</p>}
          {latest && !repeated && <p className="chat-topic">{latest}</p>}
          <time className="chat-card-when" dateTime={entry.published}>
            {formatWhen(entry.published)}
          </time>
        </a>
      </div>
    </article>
  )
}
