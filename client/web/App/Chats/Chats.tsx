import { useEffect, useState } from 'react'
import PageHeader from '../PageHeader'
import { readConversation, setPublic, type ConversationDetail } from '../api'

export default function Chats({ path, onBack }: { path: string; onBack: () => void }) {
  const id = Number(/^\/chats\/(\d+)/.exec(path)?.[1] ?? 0)
  const [detail, setDetail] = useState<ConversationDetail | null>(null)
  const [branches, setBranches] = useState(false)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  useEffect(() => {
    if (!id) return
    let current = true
    void readConversation(id, branches)
      .then((data) => {
        if (current) {
          setDetail(data)
          setError('')
        }
      })
      .catch(() => {
        if (current) setError('加载失败，请重试。')
      })
    return () => {
      current = false
    }
  }, [id, branches])
  async function togglePublic() {
    if (!detail || busy) return
    setBusy(true)
    try {
      await setPublic(`c${id}`, !detail.container.public)
      setDetail(await readConversation(id, branches))
      setError('')
    } catch {
      setError('操作失败，请重试。')
    } finally {
      setBusy(false)
    }
  }
  return (
    <>
      <PageHeader
        title={detail?.container.title || detail?.container.source || '对话'}
        subpage
        onBack={onBack}
      />
      <section className="settings chats" aria-label="对话">
        {detail && (
          <>
            <div className="chat-meta">
              {detail.container.source}
              {detail.container.cwd && <> · {detail.container.cwd}</>}
              <br />
              创建于 {new Date(detail.container.createdAt).toLocaleString('zh-CN')} · 更新于{' '}
              {new Date(detail.container.updatedAt).toLocaleString('zh-CN')}
            </div>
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
                {detail.container.public ? '取消公开' : '公开'}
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
            <div className="chat-turns">
              {detail.turns.map((turn, index) => (
                <article className="chat-turn" key={index}>
                  <div className="chat-turn-head">
                    <strong>{turn.actorName || (turn.isSelf ? '我' : '其他')}</strong>
                    <time dateTime={turn.ts}>{new Date(turn.ts).toLocaleString('zh-CN')}</time>
                  </div>
                  {turn.text && <p className={turn.isSelf ? 'chat-self' : ''}>{turn.text}</p>}
                  {turn.tools.map((tool, i) => (
                    <span className="chip chat-tool" key={i}>
                      {tool}
                    </span>
                  ))}
                </article>
              ))}
            </div>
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
