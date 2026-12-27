import { expect, it } from 'vitest'
import { nextVersions } from './versions'

it('offers the versions after the latest one, written the same way', () => {
  expect(nextVersions('v3.37.1').map((n) => n.tag)).toEqual(['v3.37.2', 'v3.38.0', 'v4.0.0'])
  expect(nextVersions('1.2').map((n) => n.tag)).toEqual(['1.2.1', '1.3.0', '2.0.0'])
  expect(nextVersions('nightly')).toEqual([])
  expect(nextVersions()).toEqual([])
})
