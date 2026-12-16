import { describe, expect, it } from 'vitest'
import { listRenderers, pickRenderer, type Renderer } from './index'

const card = () => null
const renderer = (name: string, source: string[], kind?: string[]): Renderer => ({ name, match: { source, kind }, card, page: card })
const rules = [renderer('short', ['sample*']), renderer('long', ['sample-long*']), renderer('exact', ['sample-long-one']), renderer('kind', ['sample-long-one'], ['Create'])]
describe('renderer selection', () => {
  it('chooses the most specific matching rule', () => {
    expect(pickRenderer('sample-other', 'Create', rules).name).toBe('short')
    expect(pickRenderer('sample-long-two', 'Create', rules).name).toBe('long')
    expect(pickRenderer('sample-long-one', 'Like', rules).name).toBe('exact')
    expect(pickRenderer('sample-long-one', 'Create', rules).name).toBe('kind')
    expect(pickRenderer('other', 'Create', rules).name).toBe('markdown')
  })

  it('picks the built-in renderer for a platform, and Markdown for the rest', () => {
    expect(pickRenderer('weibo-user', 'Create').name).toBe('weibo')
    expect(pickRenderer('xiaohongshu', 'Announce').name).toBe('xiaohongshu')
    expect(pickRenderer('github', 'Create').name).toBe('markdown')
  })

  it('has a card and a page of its own for posts and conversations alike', () => {
    for (const [source, kind] of [['github', 'Create'], ['weibo', 'Announce'], ['codex-laptop', 'Chat']]) {
      const picked = pickRenderer(source, kind)
      expect(picked.card).not.toBe(picked.page)
    }
  })

  it('draws a conversation by its kind, whatever its source is called', () => {
    for (const source of ['codex-laptop', 'pi-desk', 'chat', '']) {
      const picked = pickRenderer(source, 'Chat')
      expect(picked.name).toBe('conversation')
    }
  })

  it('lets a renderer of one source take over the conversation page and card', () => {
    const own: Renderer = { name: 'own', match: { source: ['codex-*'], kind: ['Chat'] }, card, page: card }
    const all: Renderer[] = [{ name: 'conversation', match: { kind: ['Chat'] }, card, page: card }, own]
    expect(pickRenderer('codex-laptop', 'Chat', all).name).toBe('own')
    expect(pickRenderer('pi-desk', 'Chat', all).name).toBe('conversation')
  })
})

describe('the renderer list', () => {
  it('names each built-in renderer with what it adapts, and the Markdown one as the fallback', () => {
    const list = listRenderers()
    expect(list.find((r) => r.name === 'weibo')?.match).toEqual(['source=weibo*'])
    expect(list.find((r) => r.name === 'conversation')?.match).toEqual(['kind=Chat'])
    expect(list.at(-1)).toEqual({ name: 'markdown', match: [], fallback: true })
    expect(list.filter((r) => r.fallback)).toHaveLength(1)
  })
})
