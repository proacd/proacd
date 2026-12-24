import { describe, expect, it } from 'vitest'
import { paramName, paramPath, removeParam, setParam, toParams } from './yamlParams'

const text = `# what everybody gets
image:
  repository: ghcr.io/acme/api # the image
  tag: "1.0"
replicas: 2
debug: false
hosts: [a.dev]
annotations: {}
`

describe('yamlParams', () => {
  it('shows each value by where it is', () => {
    expect(toParams(text)?.map((p) => [paramName(p.path), p.empty ?? p.value])).toEqual([
      ['image.repository', 'ghcr.io/acme/api'], ['image.tag', '1.0'], ['replicas', 2], ['debug', false], ['hosts[0]', 'a.dev'], ['annotations', '{}'],
    ])
    expect(paramPath('resources.limits.cpu')).toEqual(['resources', 'limits', 'cpu'])
    expect(paramPath('hosts[1]')).toEqual(['hosts', 1])
    expect(toParams('')).toEqual([])
    expect(toParams('- a')).toBeNull()
    expect(toParams('a: [')).toBeNull()
  })

  it('changes one value and keeps comments, quotes and types', () => {
    const changed = setParam(setParam(text, ['image', 'tag'], '1.1'), ['replicas'], 3)
    expect(changed).toContain('# what everybody gets')
    expect(changed).toContain('repository: ghcr.io/acme/api # the image')
    expect(changed).toContain('tag: "1.1"')
    expect(changed).toContain('replicas: 3')
    // A text that looks like a number stays a text.
    expect(setParam('', ['version'], '2')).toBe('version: "2"\n')
    expect(setParam('', ['resources', 'limits', 'cpu'], '500m')).toBe('resources:\n  limits:\n    cpu: 500m\n')
    expect(() => setParam(text, ['replicas', 'max'], 1)).toThrow()
  })

  it('removes a value and what is left empty by it', () => {
    expect(removeParam('a:\n  b:\n    c: 1\nd: 2\n', ['a', 'b', 'c'])).toBe('d: 2\n')
    expect(removeParam('a: 1\n', ['a'])).toBe('')
  })
})
