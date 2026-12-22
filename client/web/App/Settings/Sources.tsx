// The data sources that have written to this archive, and which of them are connected now.
import { useCallback, useEffect, useState } from 'react'
import { fetchSources, Unauthorized, type Source } from '../api'

const when = (time: string) => new Date(time).toLocaleString()

export default function Sources({ onLogin }: { onLogin: () => void }) {
  const [sources, setSources] = useState<Source[] | null>(null)
  const [failed, setFailed] = useState(false)

  const refresh = useCallback(async () => {
    try {
      setSources(await fetchSources())
      setFailed(false)
    } catch (error) {
      if (error instanceof Unauthorized) onLogin()
      else setFailed(true)
    }
  }, [onLogin])
  useEffect(() => {
    void refresh()
    // The list is read again now and then.
    const timer = window.setInterval(() => void refresh(), 30_000)
    return () => window.clearInterval(timer)
  }, [refresh])

  return (
    <div className="settings-section settings-section--list">
      <p className="settings-note">写入过档案的数据源。</p>
      {failed && (
        <p className="settings-note" role="status">
          无法加载数据源。
        </p>
      )}
      {sources && sources.length === 0 && !failed && (
        <p className="settings-note">还没有数据源写入过。</p>
      )}
      <ul className="people">
        {(sources ?? []).map((source) => (
          <li key={source.name} className="person">
            <div className="person-head">
              <strong className="person-name-text">{source.name}</strong>
            </div>
            <ul className="owner-chips" aria-label={source.name}>
              <li>{source.entries} 条</li>
              <li>最近写入 {when(source.lastObserved)}</li>
            </ul>
          </li>
        ))}
      </ul>
    </div>
  )
}
