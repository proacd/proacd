import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'

describe('index.html', () => {
  it('has no inline script: the hub serves the UI with a policy that refuses them', () => {
    const html = readFileSync('index.html', 'utf8')
    const inline = [...html.matchAll(/<script(?![^>]*\bsrc=)[^>]*>/g)]
    expect(inline).toEqual([])
  })
})
