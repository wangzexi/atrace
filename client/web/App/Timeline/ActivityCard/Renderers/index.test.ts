import { describe, expect, it } from 'vitest'
import { pickRenderer, type Renderer } from './index'
const renderer = (name: string, source: string[], kind?: string[]): Renderer => ({ name, match: { source, kind }, text: () => '' })
const rules = [renderer('short', ['sample*']), renderer('long', ['sample-long*']), renderer('exact', ['sample-long-one']), renderer('kind', ['sample-long-one'], ['Create'])]
describe('renderer selection', () => {
  it('chooses the most specific matching rule', () => {
    expect(pickRenderer('sample-other', 'Create', rules).name).toBe('short')
    expect(pickRenderer('sample-long-two', 'Create', rules).name).toBe('long')
    expect(pickRenderer('sample-long-one', 'Like', rules).name).toBe('exact')
    expect(pickRenderer('sample-long-one', 'Create', rules).name).toBe('kind')
    expect(pickRenderer('other', 'Create', rules).name).toBe('markdown')
  })
})
