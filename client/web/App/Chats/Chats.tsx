import { Transcript, peerLabel, dayTarget } from './ChatRenderer'
import { useEffect, useState, useLayoutEffect, useRef } from 'react'
import PageHeader from '../PageHeader'
import { readConversation, setPublic, type ConversationDetail } from '../api'

export default function Chats({
  id,
  targetDay,
  onBack,
}: {
  id: number
  targetDay?: string
  onBack: () => void
}) {
  const section = useRef<HTMLElement>(null)
  const located = useRef(false)
  const [detail, setDetail] = useState<ConversationDetail | null>(null)
  const [branches, setBranches] = useState(false)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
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
  const target = detail && dayTarget(detail.turns, targetDay)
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
    node.classList.add('chat-arrival')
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
  const container = detail?.container
  const peer = detail?.turns.find((t) => !t.isSelf && t.kind === 'message')?.actorName
  const title =
    container?.title && container.title !== container.source
      ? container.title
      : peerLabel(container?.source ?? '', container?.kind, peer)
  return (
    <>
      <PageHeader title={title} subpage onBack={onBack} />
      <section ref={section} className="chats" aria-label="对话">
        {detail && (
          <>
            {detail.container.cwd && (
              <details className="chat-context">
                <summary>工作目录</summary>
                {detail.container.cwd}
              </details>
            )}
            <div className="side-types">
              {detail.hasMultipleBranches && (
                <button
                  className="chip"
                  type="button"
                  aria-pressed={branches}
                  onClick={() => setBranches(!branches)}
                >
                  全部分支
                </button>
              )}
              <button
                className="chip"
                type="button"
                disabled={busy}
                onClick={() => void togglePublic()}
              >
                {detail.container.public ? '取消公开' : '公开整段对话'}
              </button>
              {detail.container.public && (
                <a
                  className="chip"
                  href={`/public/p/${detail.container.ref}.html`}
                  target="_blank"
                  rel="noopener"
                >
                  查看公开页面
                </a>
              )}
            </div>
            <Transcript
              showDate
              target={target ?? undefined}
              turns={detail.turns}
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
