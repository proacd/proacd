import { describe, expect, it } from 'vitest'
import { around, lineDiff } from './lineDiff'

describe('lineDiff', () => {
  it('marks what leaves and what arrives, and hides what is far from it', () => {
    const before = 'a\nb\nc\nd\ne\nf\ntag: 1\n'
    const after = 'a\nb\nc\nd\ne\nf\ntag: 2\n'
    expect(around(lineDiff(before, after), 1).map((l) => `${l.kind} ${l.text}`)).toEqual(['gap ⋯', 'same f', 'del tag: 1', 'add tag: 2'])
    expect(lineDiff('', 'x\n')).toEqual([{ kind: 'add', text: 'x' }])
  })
})
