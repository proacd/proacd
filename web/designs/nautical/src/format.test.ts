import { describe, expect, it } from 'vitest'
import { formatTime, shortRevision, stageMessage, tone } from './format'

describe('format', () => {
  it('shortens only full commit ids', () => {
    expect(shortRevision('0123456789abcdef0123456789abcdef01234567')).toBe('0123456')
    expect(shortRevision('v1.2.0')).toBe('v1.2.0')
    expect(shortRevision('main')).toBe('main')
    expect(shortRevision(undefined)).toBe('–')
  })

  it('maps statuses to tones', () => {
    expect(tone('Synced')).toBe('good')
    expect(tone('OutOfSync')).toBe('warn')
    expect(tone('WaitingApproval')).toBe('warn')
    expect(tone('Failed')).toBe('bad')
    expect(tone('Unknown')).toBe('muted')
    expect(tone(undefined)).toBe('muted')
  })

  it('hides the kubectl hint from stage messages', () => {
    expect(stageMessage('1 file(s) differ (image.yaml). Approve it with: proa pipeline approve p s (proposal a)')).toBe('1 file(s) differ (image.yaml)')
    expect(stageMessage('Up to date')).toBe('Up to date')
    expect(stageMessage(undefined)).toBe('')
  })

  it('does not break on a bad date', () => {
    expect(formatTime('nope', 'en')).toBe('–')
    expect(formatTime(undefined, 'en')).toBe('–')
  })
})
