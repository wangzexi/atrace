import type { ReactNode } from 'react'
import type { Renderer } from './index'

export function links(text: string): ReactNode[] {
  const nodes: ReactNode[] = []
  let last = 0
  for (const match of text.matchAll(/https?:\/\/[^\s<>]+/g)) {
    nodes.push(text.slice(last, match.index))
    nodes.push(<a key={match.index} href={match[0]} target="_blank" rel="noopener noreferrer">{match[0]}</a>)
    last = match.index + match[0].length
  }
  nodes.push(text.slice(last))
  return nodes
}

const plain: Renderer = {
  name: 'plain',
  match: { source: ['zhihu*', 'bilibili*', 'douyin*', 'x', 'x-*', 'github-star*'] },
  text: (post) => links(post.content),
}
export default plain
