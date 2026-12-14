import { useEffect, useState } from 'react'
import PageHeader from '../PageHeader'
import { fetchConversations, readConversation, setPublic, type ConversationDetail, type ConversationSummary } from '../api'

export default function Chats({ path, onNavigate, onBack }: { path: string; onNavigate: (path: string) => void; onBack: () => void }) {
  const id = Number(/^\/chats\/(\d+)/.exec(path)?.[1] ?? 0)
  const [items, setItems] = useState<ConversationSummary[]>([])
  const [detail, setDetail] = useState<ConversationDetail | null>(null)
  const [source, setSource] = useState('')
  const [query, setQuery] = useState('')
  const [branches, setBranches] = useState(false)
  const [error, setError] = useState('')
  const [loading, setLoading] = useState(true)
  const [busy, setBusy] = useState(false)
  useEffect(() => { setBranches(false); setDetail(null); setError('') }, [id])
  useEffect(() => {
    if (id) return
    let current = true
    setLoading(true)
    const timer = window.setTimeout(() => {
      void fetchConversations('', query)
        .then((data) => {
          if (!current) return
          setItems(data)
          setError('')
        })
        .catch(() => { if (current) setError('加载失败，请重试。') })
        .finally(() => { if (current) setLoading(false) })
    }, 200)
    return () => { current = false; window.clearTimeout(timer) }
  }, [id, query])
  useEffect(() => {
    if (!id) return
    let current = true
    void readConversation(id, branches).then((data) => { if (current) { setDetail(data); setError('') } }).catch(() => { if (current) setError('加载失败，请重试。') })
    return () => { current = false }
  }, [id, branches])
  async function togglePublic() {
    if (!detail || busy) return
    setBusy(true)
    try {
      await setPublic(`c${id}`, !detail.container.public)
      setDetail(await readConversation(id, branches))
      setError('')
    } catch { setError('操作失败，请重试。') } finally { setBusy(false) }
  }
  const sources = [...new Set([...items.map((item) => item.source), source].filter(Boolean))]
  const visible = items.filter((item) => !source || item.source === source)
  return <>
    <PageHeader title={id ? (detail?.container.title || detail?.container.source || '对话') : '对话'} subpage onBack={onBack} />
    <section className="settings chats" aria-label="对话">
      {!id ? <>
        <div className="side-search"><input type="search" aria-label="搜索对话" placeholder="搜索对话" value={query} onChange={(event) => setQuery(event.target.value)} /></div>
        <div className="side-types" role="group" aria-label="来源">
          {['', ...sources].map((value) => <button key={value} className="chip" type="button" aria-pressed={source === value} onClick={() => setSource(value)}>{value || '全部'}</button>)}
        </div>
        <nav className="settings-menu" aria-label="对话列表">
          {visible.map((item) => <a key={item.id} className="settings-menu-item chat-item" href={`/chats/${item.id}`} onClick={(event) => { if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return; event.preventDefault(); onNavigate(`/chats/${item.id}`) }}>
            <span><strong>{item.title || item.source}</strong><small>{item.preview}</small><small>{item.source} · {item.messageCount} 条 · {new Date(item.updatedAt).toLocaleDateString('zh-CN')}</small></span>
          </a>)}
        </nav>
        {loading && <p className="feed-status">加载中…</p>}
        {!loading && !visible.length && !error && <p className="feed-status">没有找到对话。</p>}
      </> : detail && <>
        <div className="chat-meta">{detail.container.source}{detail.container.cwd && <> · {detail.container.cwd}</>}<br />创建于 {new Date(detail.container.createdAt).toLocaleString('zh-CN')} · 更新于 {new Date(detail.container.updatedAt).toLocaleString('zh-CN')}</div>
        <div className="side-types">
          {detail.hasMultipleBranches && <button className="chip" type="button" aria-pressed={branches} onClick={() => setBranches(!branches)}>全部分支</button>}
          <button className="chip" type="button" disabled={busy} onClick={() => void togglePublic()}>{detail.container.public ? '取消公开' : '公开'}</button>
          {detail.container.public && <a className="chip" href={`/public/p/${detail.container.ref}.html`} target="_blank" rel="noopener">查看公开页面</a>}
        </div>
        <div className="chat-turns">{detail.turns.map((turn, index) => <article className="chat-turn" key={index}>
          <div className="chat-turn-head"><strong>{turn.actorName || (turn.isSelf ? '我' : '其他')}</strong><time dateTime={turn.ts}>{new Date(turn.ts).toLocaleString('zh-CN')}</time></div>
          {turn.text && <p className={turn.isSelf ? 'chat-self' : ''}>{turn.text}</p>}
          {turn.tools.map((tool, i) => <span className="chip chat-tool" key={i}>{tool}</span>)}
        </article>)}</div>
      </>}
      {id > 0 && !detail && !error && <p className="feed-status">加载中…</p>}
      {error && <p className="feed-status" role="status">{error}</p>}
    </section>
  </>
}
