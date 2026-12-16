import type { ComponentType } from 'react'
import type { Entry } from '../../../api'
import type { Actions } from '../ActivityCard'
import { conversation } from './conversation/conversation'
import { markdownBody } from './markdown'
import { plainBody, plainSources } from './plain'
import { postRenderer } from './post'
import { weiboBody } from './weibo'
import { xiaohongshuBody } from './xiaohongshu'

interface CardProps extends Actions {
  entry: Entry
}
interface PageProps extends CardProps {
  // The page opened at a part of the entry (the address after #): one day of a conversation.
  targetDay?: string
  // The page's own parameters, the address after ? (which branches of a conversation). The shell reads the
  // entry with them, so changing them reads it again.
  search: string
  onSearch: (search: string) => void
}

// A renderer says what it adapts (source globs, optionally kinds) and how to draw it. The page shell draws
// nothing of its own about any platform or kind: it asks pickRenderer and uses the answer.
//   card: the entry in the timeline.
//   page: the entry on a page of its own.
// They are separate, so a renderer can draw the two differently (a long article, a whole conversation).
export interface Renderer {
  name: string
  match?: { source?: string[]; kind?: string[] }
  card: ComponentType<CardProps>
  page: ComponentType<PageProps>
}

const markdown = postRenderer('markdown', markdownBody)
const builtins = [
  postRenderer('weibo', weiboBody, { source: ['weibo*'] }),
  postRenderer('xiaohongshu', xiaohongshuBody, { source: ['xiaohongshu*'] }),
  postRenderer('plain', plainBody, { source: plainSources }),
  conversation,
]

// The built-in renderers and what each adapts, for the settings page. The Markdown one is the fallback.
export function listRenderers(): { name: string; match: string[]; fallback: boolean }[] {
  return [
    ...builtins.map((r) => ({
      name: r.name,
      match: [...(r.match?.source ?? []).map((s) => `source=${s}`), ...(r.match?.kind ?? []).map((k) => `kind=${k}`)],
      fallback: false,
    })),
    { name: markdown.name, match: [], fallback: true },
  ]
}

export function pickRenderer(source: string, kind: string, renderers: Renderer[] = builtins, fallback: Renderer = markdown): Renderer {
  let best = fallback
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
