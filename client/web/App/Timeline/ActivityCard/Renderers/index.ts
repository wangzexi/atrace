import type { ReactNode } from 'react'
import type { Post } from '../../../api'
import markdown from './markdown'
import weibo from './weibo'
import xiaohongshu from './xiaohongshu'
import plain from './plain'

export interface Renderer {
  name: string
  match?: { source?: string[]; kind?: string[] }
  text: (post: Post) => ReactNode
  html?: boolean
}

const builtins = [weibo, xiaohongshu, plain]

export function pickRenderer(source: string, kind: string, renderers: Renderer[] = builtins): Renderer {
  let best = markdown
  let score = [-1, -1, -1]
  for (const renderer of renderers) {
    const match = renderer.match
    if (!match || (match.kind && !match.kind.includes(kind))) continue
    let sourceScore = [0, 0]
    if (match.source) {
      const matches = match.source.filter((pattern) => {
        const regex = new RegExp('^' + pattern.split('*').map((part) => part.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')).join('.*') + '$')
        return regex.test(source)
      })
      if (!matches.length) continue
      sourceScore = matches.map((pattern) => [pattern.includes('*') ? 1 : 2, pattern.replaceAll('*', '').length])
        .sort((a, b) => b[0] - a[0] || b[1] - a[1])[0]
    }
    const next = [...sourceScore, match.kind ? 1 : 0]
    if (next[0] > score[0] || (next[0] === score[0] && (next[1] > score[1] || (next[1] === score[1] && next[2] > score[2])))) {
      best = renderer
      score = next
    }
  }
  return best
}
