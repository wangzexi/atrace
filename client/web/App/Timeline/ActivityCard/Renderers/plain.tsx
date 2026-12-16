import type { ReactNode } from 'react'
import type { Body } from './body'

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

export const plainBody: Body = { text: (post) => links(post.content) }
export const plainSources = ['zhihu*', 'bilibili*', 'douyin*', 'x', 'x-*', 'github-star*']
