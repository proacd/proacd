import { describe, expect, it } from 'vitest'
import { durationSeconds, formatTime, shortRevision, stageMessage, tone, until } from './format'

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

  it('reads Go durations and counts down to a time', () => {
    expect(durationSeconds('72h0m0s')).toBe(259200)
    expect(durationSeconds('1h30m')).toBe(5400)
    expect(durationSeconds(undefined)).toBe(0)
    expect(durationSeconds('soon')).toBe(0)
    const now = Date.UTC(2026, 11, 1, 9, 0, 0)
    expect(until(new Date(now + (2 * 86400 + 4 * 3600) * 1000).toISOString(), now)).toBe('2d 4h')
    expect(until(new Date(now + 3 * 86400 * 1000).toISOString(), now)).toBe('3d')
    expect(until(new Date(now + (5 * 3600 + 10 * 60) * 1000).toISOString(), now)).toBe('5h 10m')
    expect(until(new Date(now + 30 * 1000).toISOString(), now)).toBe('1m')
    expect(until(new Date(now - 1000).toISOString(), now)).toBe('1m')
    expect(until('nope', now)).toBe('')
  })

  it('does not break on a bad date', () => {
    expect(formatTime('nope', 'en')).toBe('–')
    expect(formatTime(undefined, 'en')).toBe('–')
  })
})
