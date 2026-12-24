import { describe, expect, it } from 'vitest'
import { change, differences, remove, setScope, settingsOf } from './settings'

const values = { common: 'port: 80\nreplicas: 1\n', environment: 'replicas: 2\n', release: 'image:\n  tag: "1.0"\n', revision: 'r1' }
const find = (v: typeof values, name: string) => settingsOf(v).find((s) => s.name === name)!

describe('settings', () => {
  it('changes a general value only here, unless asked for everywhere', () => {
    const here = change(values, find(values, 'port'), 81)
    expect(here.common).toBe(values.common)
    expect(here.environment).toContain('port: 81')
    expect(differences(values, here)).toEqual([{ name: 'port', before: 80, after: 81, everywhere: false }])

    const all = setScope(here, find(here, 'port'), 'all')
    expect(all.common).toContain('port: 81')
    expect(all.environment).not.toContain('port')
    expect(differences(values, all)[0].everywhere).toBe(true)
  })

  it('goes back to the general value', () => {
    expect(find(remove(values, find(values, 'replicas')), 'replicas').value).toBe(1)
  })
})
