import { describe, expect, it } from 'vitest'
import { renderToStaticMarkup } from 'react-dom/server'
import type { Post } from '../../../api'
import { weiboBody } from '../Renderers/weibo'
import { xiaohongshuBody } from '../Renderers/xiaohongshu'
import type { Body } from '../Renderers/body'
function render(body: Body, text: string) {
  return renderToStaticMarkup(<>{body.text({ content: text } as Post)}</>)
}
describe('emoji renderers', () => {
  it('renders Weibo emoji and aliases', () => {
    const result = render(weiboBody, '[傻眼] [淚] [unknown] <script>')
    expect(result.match(/<img /g)).toHaveLength(2)
    expect(result).toContain('[unknown] &lt;script&gt;')
  })
  it('keeps emoji maps separate', () => {
    expect(render(xiaohongshuBody, '[微笑R] [傻眼]')).toContain('alt="[微笑R]"')
  })
})
