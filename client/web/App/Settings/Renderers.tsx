// The renderers that decide how a post's text is shown. They are optional and built in for now.
import { listRenderers } from '../Timeline/ActivityCard/Renderers'

export default function Renderers() {
  return (
    <div className="settings-section settings-section--list">
      <p className="settings-note">
        渲染器决定一条内容怎么显示，是可选的。没有匹配的渲染器时用 Markdown 显示，内容不会少。
      </p>
      <ul className="people">
        {listRenderers().map((renderer) => (
          <li key={renderer.name} className="person">
            <div className="person-head">
              <strong className="person-name-text">{renderer.name}</strong>
              {renderer.fallback && <span className="person-owner">兜底</span>}
            </div>
            <ul className="owner-chips" aria-label={renderer.name}>
              {renderer.match.length ? (
                renderer.match.map((rule) => <li key={rule}>{rule}</li>)
              ) : (
                <li>其余全部内容</li>
              )}
            </ul>
          </li>
        ))}
      </ul>
    </div>
  )
}
