import { Transcript, dayTarget, archiveDay, sourceInfo } from './ChatRenderer'
import { useEffect, useState, useLayoutEffect, useRef } from 'react'
import { Check, Ellipsis, Globe, GlobeOff, Info } from 'lucide-react'
import Verb from '../../Verb'
import type { Entry } from '../../../../api'

// A popover closes on a click elsewhere or on Esc.
function useDismiss(open: boolean, set: (open: boolean) => void) {
  const ref = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (!open) return
    const away = (event: MouseEvent) => {
      if (!ref.current?.contains(event.target as Node)) set(false)
    }
    const escape = (event: KeyboardEvent) => event.key === 'Escape' && set(false)
    document.addEventListener('mousedown', away)
    document.addEventListener('keydown', escape)
    return () => {
      document.removeEventListener('mousedown', away)
      document.removeEventListener('keydown', escape)
    }
  }, [open, set])
  return ref
}

const ROUNDS = 8
const when = new Intl.DateTimeFormat('zh-CN', {
  month: 'long',
  day: 'numeric',
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
})

// A conversation's page. Its data is the entry the page shell read: the messages are the replies, the
// data source's own words about it are the meta. The address says which branches (?branches=true).
export default function Chats({
  entry,
  targetDay,
  search,
  onSearch,
  onPublic,
}: {
  entry: Entry
  targetDay?: string
  search: string
  onSearch: (search: string) => void
  onPublic: (entry: Entry) => void
}) {
  const section = useRef<HTMLElement>(null)
  const located = useRef(false)
  const owner = entry.canManage
  const branches = new URLSearchParams(search).get('branches') === 'true'
  const [menu, setMenu] = useState(false)
  const menuRef = useDismiss(menu, setMenu)
  const [info, setInfo] = useState(false)
  const infoRef = useDismiss(info, setInfo)
  const messages = entry.replies ?? []
  // A day that is not on the branch shown is looked for on all of them.
  useEffect(() => {
    if (
      !located.current &&
      targetDay &&
      !branches &&
      entry.hasMultipleBranches &&
      !dayTarget(messages, targetDay)
    )
      onSearch('?branches=true')
  }, [entry, messages, targetDay, branches, onSearch])
  // The last day of a conversation is its end, where it opens anyway; an earlier day is found.
  const found = dayTarget(messages, targetDay)
  const target =
    found &&
    archiveDay(found.published) !== archiveDay(messages.at(-1)?.published ?? found.published)
      ? found
      : null

  // A conversation opens at its end, where the latest is. Older rounds (one of the owner's
  // messages and the answer to it) are rendered as the reader scrolls up to them.
  const [rounds, setRounds] = useState(ROUNDS)
  const turns = messages
  const starts = turns.flatMap((t, i) => (t.isSelf ? [i] : []))
  const needed = target
    ? starts.length - starts.filter((i) => i <= turns.indexOf(target)).length + 1
    : 0
  const shown = Math.max(rounds, needed)
  const from = starts.length > shown ? starts[starts.length - shown] : 0
  const top = useRef<HTMLDivElement>(null)
  const positioned = useRef(false)
  const grown = useRef(0)
  useLayoutEffect(() => {
    if (!positioned.current) {
      positioned.current = true
      if (!target) window.scrollTo(0, document.documentElement.scrollHeight)
    } else if (grown.current) {
      // Rounds added above keep what the reader was looking at where it was, except at the very
      // top, where the reader wants the top.
      if (window.scrollY > 0)
        window.scrollTo(0, window.scrollY + document.documentElement.scrollHeight - grown.current)
      grown.current = 0
    }
  }, [entry, from, target])
  useEffect(() => {
    const el = top.current
    if (!el || from === 0) return
    const observer = new IntersectionObserver(
      (hits) => {
        if (!hits.some((hit) => hit.isIntersecting)) return
        grown.current = document.documentElement.scrollHeight
        setRounds((now) => Math.max(now, shown) + ROUNDS)
      },
      { rootMargin: '400px 0px 0px 0px' },
    )
    observer.observe(el)
    return () => observer.disconnect()
  }, [from, shown])
  useLayoutEffect(() => {
    if (!target || located.current) return
    const node = section.current?.querySelector<HTMLElement>('[data-chat-target]')
    if (!node) return
    located.current = true
    const header = section.current?.previousElementSibling?.getBoundingClientRect().height ?? 56
    const top = node.getBoundingClientRect().top
    if (top < header || top > window.innerHeight * 0.4) {
      window.scrollTo(0, Math.max(0, window.scrollY + top - header - 24))
    }
  }, [target])
  function togglePublic() {
    if (
      !entry.public &&
      !window.confirm(
        '公开这段会话？访客能看到会话文字和工具名称，看不到工作目录、设备、会话编号和运行环境。',
      )
    )
      return
    onPublic(entry)
  }
  return (
    <>
      <section ref={section} className="chats" aria-label="会话">
        {
          <div className="chat-head">
            {owner && (
              <div className="entry-more">
                <div className="chat-menu" ref={infoRef}>
                  <button
                    className="entry-more-button"
                    type="button"
                    aria-label="会话信息"
                    aria-expanded={info}
                    data-tip={info ? undefined : '信息'}
                    onClick={() => setInfo(!info)}
                  >
                    <Info aria-hidden="true" strokeWidth={2} />
                  </button>
                  {info && (
                    <dl className="entry-menu chat-info">
                      {sourceInfo(entry.meta).map(([label, value]) => (
                        <div key={label}>
                          <dt>{label}</dt>
                          <dd className={label === '工作目录' ? 'mono' : undefined}>{value}</dd>
                        </div>
                      ))}
                      {typeof entry.meta?.environment === 'string' && entry.meta.environment && (
                        <div>
                          <dt>运行环境</dt>
                          <dd>
                            <pre>{entry.meta?.environment as string}</pre>
                          </dd>
                        </div>
                      )}
                      <div>
                        <dt>消息</dt>
                        <dd>{entry.messageCount} 条</dd>
                      </div>
                      <div>
                        <dt>时间</dt>
                        <dd>
                          {when.format(new Date(entry.createdAt ?? entry.observed))} –{' '}
                          {when.format(new Date(entry.updatedAt ?? entry.observed))}
                        </dd>
                      </div>
                      <div>
                        <dt>会话 ID</dt>
                        <dd className="mono">{entry.id}</dd>
                      </div>
                    </dl>
                  )}
                </div>
                <button
                  className="entry-more-button"
                  type="button"
                  aria-label={entry.public ? '已公开，点击取消公开' : '未公开，点击公开'}
                  aria-pressed={entry.public}
                  data-tip={entry.public ? '已公开' : '未公开'}
                  onClick={togglePublic}
                >
                  {entry.public ? (
                    <Globe aria-hidden="true" strokeWidth={2} />
                  ) : (
                    <GlobeOff aria-hidden="true" strokeWidth={2} />
                  )}
                </button>
                {entry.hasMultipleBranches && (
                  <div className="chat-menu" ref={menuRef}>
                    <button
                      className="entry-more-button"
                      type="button"
                      aria-label="更多"
                      aria-expanded={menu}
                      data-tip={menu ? undefined : '更多'}
                      onClick={() => setMenu(!menu)}
                    >
                      <Ellipsis aria-hidden="true" strokeWidth={2} />
                    </button>
                    {menu && (
                      <div className="entry-menu" role="menu">
                        {entry.hasMultipleBranches && (
                          <button
                            type="button"
                            role="menuitemcheckbox"
                            aria-checked={branches}
                            onClick={() => {
                              onSearch(branches ? '' : '?branches=true')
                              setMenu(false)
                            }}
                          >
                            全部分支
                            {branches && <Check size={14} aria-hidden="true" />}
                          </button>
                        )}
                      </div>
                    )}
                  </div>
                )}
              </div>
            )}
            <div className="entry-head chat-heading">
              <strong>{entry.chatSelf || '我'}</strong>
              <Verb action="会话" />
            </div>
            {entry.post?.title && <p className="entry-title chat-title">{entry.post.title}</p>}
          </div>
        }
        {
          <>
            <div ref={top} />
            <Transcript
              atStart={from === 0}
              target={target ?? undefined}
              turns={from ? turns.slice(from) : turns}
              ai={/^(agy|claude|codex|pi)(-|$)/.test(entry.source)}
            />
          </>
        }
      </section>
    </>
  )
}
