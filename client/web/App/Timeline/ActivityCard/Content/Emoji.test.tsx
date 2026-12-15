import { describe, expect, it } from 'vitest'
import { renderToStaticMarkup } from 'react-dom/server'
import type { Post } from '../../../api'
import { pickRenderer } from '../Renderers'
function render(source: string, text: string) {
  return renderToStaticMarkup(<>{pickRenderer(source, 'Create').text({ content: text } as Post)}</>)
}
describe('emoji renderers', () => {
  it('renders Weibo emoji and aliases', () => {
    const result = render('weibo-test', '[傻眼] [淚] [unknown] <script>')
    expect(result.match(/<img /g)).toHaveLength(2)
    expect(result).toContain('[unknown] &lt;script&gt;')
  })
  it('keeps emoji maps separate', () => {
    expect(render('xiaohongshu-test', '[微笑R] [傻眼]')).toContain('alt="[微笑R]"')
  })
})
