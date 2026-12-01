import { renderToStaticMarkup } from 'react-dom/server'
import { expect, it } from 'vitest'
import Media from './Media'

it('renders a Live Photo as a still image without video controls or a text badge', () => {
  const html = renderToStaticMarkup(
    <Media
      images={['/files/still', '/files/normal']}
      videos={[]}
      livePhotos={{ '/files/still': '/files/motion' }}
      onImage={() => {}}
    />,
  )
  expect(html).toContain('src="/files/still"')
  expect(html).toContain('播放实况照片 1')
  expect(html).toContain('alt="配图 2"')
  expect(html).not.toContain('LIVE')
  expect(html).not.toContain('<video')
  expect(html).not.toContain('entry-videos')
})
