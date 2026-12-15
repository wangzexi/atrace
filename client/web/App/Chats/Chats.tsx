import { Transcript, dayTarget, archiveDay, sourceInfo, isContext } from './ChatRenderer'
import { useEffect, useState, useLayoutEffect, useRef } from 'react'
import { Check, ChevronRight, Ellipsis, Globe, GlobeOff, Info } from 'lucide-react'
import Verb from '../Timeline/ActivityCard/Verb'
import { readConversation, setPublic, type ConversationDetail } from '../api'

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

export default function Chats({ id, targetDay }: { id: number; targetDay?: string }) {
  const section = useRef<HTMLElement>(null)
  const located = useRef(false)
  const [detail, setDetail] = useState<ConversationDetail | null>(null)
  const [branches, setBranches] = useState(false)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [menu, setMenu] = useState(false)
  const menuRef = useDismiss(menu, setMenu)
  const [info, setInfo] = useState(false)
  const infoRef = useDismiss(info, setInfo)
  useEffect(() => {
    if (!id) return
    let current = true
    void readConversation(id, branches)
      .then((data) => {
        if (!current) return
        if (
          !located.current &&
          targetDay &&
          !branches &&
          data.hasMultipleBranches &&
          !dayTarget(data.turns, targetDay)
        ) {
          setBranches(true)
          return
        }
        setDetail(data)
        setError('')
      })
      .catch(() => {
        if (current) setError('加载失败，请重试。')
      })
    return () => {
      current = false
    }
  }, [id, branches, targetDay])
  // The last day of a conversation is its end, where it opens anyway; an earlier day is found.
  const found = detail && dayTarget(detail.turns, targetDay)
  const target =
    found && archiveDay(found.ts) !== archiveDay(detail.turns.at(-1)?.ts ?? found.ts) ? found : null

  // A conversation opens at its end, where the latest is. Older rounds (one of the owner's
  // messages and the answer to it) are rendered as the reader scrolls up to them.
  const [rounds, setRounds] = useState(ROUNDS)
  const turns = detail?.turns ?? []
  const starts = turns.flatMap((t, i) => (t.isSelf && !isContext(t) ? [i] : []))
  const needed = target
    ? starts.length - starts.filter((i) => i <= turns.indexOf(target)).length + 1
    : 0
  const shown = Math.max(rounds, needed)
  const from = starts.length > shown ? starts[starts.length - shown] : 0
  const top = useRef<HTMLDivElement>(null)
  const positioned = useRef(false)
  const grown = useRef(0)
  useLayoutEffect(() => {
    if (!detail) return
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
  }, [detail, from, target])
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
  async function togglePublic() {
    if (!detail || busy) return
    if (
      !detail.container.public &&
      !window.confirm(
        '公开当前分支的完整对话？折叠的运行环境、工具记录和文件路径也可能出现在公开页面中。',
      )
    )
      return
    setBusy(true)
    try {
      await setPublic(`c${String(id).padStart(2, '0')}`, !detail.container.public)
      setDetail(await readConversation(id, branches))
      setError('')
    } catch {
      setError('操作失败，请重试。')
    } finally {
      setBusy(false)
    }
  }
  const env = detail?.turns
    .filter(isContext)
    .map((t) => t.text.trim())
    .join('\n\n')
  return (
    <>
      <section ref={section} className="chats" aria-label="对话">
        {detail && (
          <div className="chat-head">
            <div className="entry-more">
              <div className="chat-menu" ref={infoRef}>
                <button
                  className="entry-more-button"
                  type="button"
                  aria-label="对话信息"
                  aria-expanded={info}
                  data-tip={info ? undefined : '信息'}
                  onClick={() => setInfo(!info)}
                >
                  <Info aria-hidden="true" strokeWidth={2} />
                </button>
                {info && (
                  <dl className="entry-menu chat-info">
                    {sourceInfo(detail.container.meta).map(([label, value]) => (
                      <div key={label}>
                        <dt>{label}</dt>
                        <dd className={label === '工作目录' ? 'mono' : undefined}>{value}</dd>
                      </div>
                    ))}
                    <div>
                      <dt>消息</dt>
                      <dd>{detail.container.messageCount} 条</dd>
                    </div>
                    <div>
                      <dt>时间</dt>
                      <dd>
                        {when.format(new Date(detail.container.createdAt))} –{' '}
                        {when.format(new Date(detail.container.updatedAt))}
                      </dd>
                    </div>
                    <div>
                      <dt>会话 ID</dt>
                      <dd className="mono">{detail.container.nativeId}</dd>
                    </div>
                    {env && (
                      <details>
                        <summary>
                          <ChevronRight size={14} aria-hidden="true" />
                          运行环境
                        </summary>
                        <pre>{env}</pre>
                      </details>
                    )}
                  </dl>
                )}
              </div>
              <button
                className="entry-more-button"
                type="button"
                disabled={busy}
                aria-label={detail.container.public ? '已公开，点击取消公开' : '未公开，点击公开'}
                aria-pressed={detail.container.public}
                data-tip={detail.container.public ? '已公开' : '未公开'}
                onClick={() => void togglePublic()}
              >
                {detail.container.public ? (
                  <Globe aria-hidden="true" strokeWidth={2} />
                ) : (
                  <GlobeOff aria-hidden="true" strokeWidth={2} />
                )}
              </button>
              {(detail.hasMultipleBranches || detail.container.public) && (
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
                      {detail.hasMultipleBranches && (
                        <button
                          type="button"
                          role="menuitemcheckbox"
                          aria-checked={branches}
                          onClick={() => {
                            setBranches(!branches)
                            setMenu(false)
                          }}
                        >
                          全部分支
                          {branches && <Check size={14} aria-hidden="true" />}
                        </button>
                      )}
                      {detail.container.public && (
                        <a
                          role="menuitem"
                          href={`/public/p/${detail.container.ref}.html`}
                          target="_blank"
                          rel="noopener"
                        >
                          查看公开页面
                        </a>
                      )}
                    </div>
                  )}
                </div>
              )}
            </div>
            <div className="entry-head chat-heading">
              <strong>{detail.chatSelf || '我'}</strong>
              <Verb action="对话" />
            </div>
            {detail.container.title && (
              <p className="entry-title chat-title">{detail.container.title}</p>
            )}
          </div>
        )}
        {detail && (
          <>
            <div ref={top} />
            <Transcript
              atStart={from === 0}
              target={target ?? undefined}
              turns={from ? detail.turns.slice(from) : detail.turns}
              ai={detail.container.kind === 'ai'}
            />
          </>
        )}
        {id > 0 && !detail && !error && <p className="feed-status">加载中…</p>}
        {error && (
          <p className="feed-status" role="status">
            {error}
          </p>
        )}
      </section>
    </>
  )
}
