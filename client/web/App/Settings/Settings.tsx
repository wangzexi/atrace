import { ChevronRight, Users, Database, Paintbrush } from 'lucide-react'
import PageHeader from '../PageHeader'
import Sources from './Sources'
import Renderers from './Renderers'
import People from './People'

const pages = [
  { path: '/settings/people/', title: '人物', description: '平台账号归属与人物顺序', icon: Users },
  { path: '/settings/sources/', title: '数据源', description: '写入过档案的数据源', icon: Database },
  { path: '/settings/renderers/', title: '渲染器', description: '内容怎么显示，可选', icon: Paintbrush },
]

export default function Settings({
  path,
  onOwner,
  onLogin,
  onNavigate,
  onBack,
}: {
  path: string
  onOwner: () => void
  onLogin: () => void
  onNavigate: (path: string) => void
  onBack: () => void
}) {
  const page = pages.find((item) => item.path === path)
  return (
    <>
      <PageHeader title={page?.title ?? '设置'} subpage onBack={onBack} />
      <section className="settings" aria-label={page?.title ?? '设置'}>
        {!page ? (
          <>
            <nav className="settings-menu" aria-label="设置分类">
              {pages.map(({ path, title, description, icon: Icon }) => (
                <a
                  key={path}
                  href={path}
                  className="settings-menu-item"
                  onClick={(event) => {
                    if (
                      event.button !== 0 ||
                      event.metaKey ||
                      event.ctrlKey ||
                      event.shiftKey ||
                      event.altKey
                    )
                      return
                    event.preventDefault()
                    onNavigate(path)
                  }}
                >
                  <Icon className="settings-menu-icon" aria-hidden="true" />
                  <span>
                    <strong>{title}</strong>
                    <small>{description}</small>
                  </span>
                  <ChevronRight size={20} aria-hidden="true" />
                </a>
              ))}
            </nav>
            <div className="settings-logout">
              <button
                type="button"
                onClick={() => void fetch('/admin/logout', { method: 'POST' }).then(() => location.assign('/'))}
              >
                退出登录
              </button>
            </div>
          </>
        ) : (
          <div key={path}>
            {path === '/settings/people/' && <People onLogin={onLogin} onOwner={onOwner} />}
            {path === '/settings/sources/' && <Sources onLogin={onLogin} />}
            {path === '/settings/renderers/' && <Renderers />}
          </div>
        )}
      </section>
    </>
  )
}
