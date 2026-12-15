import { renderMarkdown } from '../Content/markdown'
import type { Renderer } from './index'

const markdown: Renderer = { name: 'markdown', text: (post) => renderMarkdown(post).html, html: true }
export default markdown
