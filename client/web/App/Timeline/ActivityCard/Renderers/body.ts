import type { ReactNode } from 'react'
import type { Post } from '../../../api'

// How the words of a post are drawn. html: the result is an HTML string (Markdown), set as the element's content.
export interface Body {
  text: (post: Post) => ReactNode
  html?: boolean
}
