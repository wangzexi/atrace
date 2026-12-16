import { renderMarkdown } from '../Content/markdown'
import type { Body } from './body'

// The default words: Markdown, with raw HTML disabled.
export const markdownBody: Body = { text: (post) => renderMarkdown(post).html, html: true }
