import { describe, expect, it } from 'vitest'
import i18n, { normalizeLanguage } from './index'
import en from './en.json'
import es from './es.json'
import ptBR from './pt-BR.json'

function keys(obj: object, prefix = ''): string[] {
  return Object.entries(obj).flatMap(([k, v]) =>
    typeof v === 'object' && v !== null ? keys(v, `${prefix}${k}.`) : [`${prefix}${k}`],
  )
}

function placeholders(text: string): string[] {
  return [...text.matchAll(/{{\s*(\w+)\s*}}/g)].map((m) => m[1]).sort()
}

function flat(obj: object, prefix = ''): Record<string, string> {
  return Object.fromEntries(
    Object.entries(obj).flatMap(([k, v]) =>
      typeof v === 'object' && v !== null ? Object.entries(flat(v, `${prefix}${k}.`)) : [[`${prefix}${k}`, String(v)]],
    ),
  )
}

describe('translations', () => {
  const base = keys(en).sort()

  it.each([
    ['pt-BR', ptBR],
    ['es', es],
  ])('%s has exactly the keys of English', (_name, tr) => {
    expect(keys(tr).sort()).toEqual(base)
  })

  it.each([
    ['pt-BR', ptBR],
    ['es', es],
  ])('%s keeps every placeholder', (_name, tr) => {
    const source = flat(en)
    const target = flat(tr)
    for (const key of base) {
      expect(placeholders(target[key]), key).toEqual(placeholders(source[key]))
    }
  })

  it('has a label for every status the API can report', () => {
    for (const s of ['Synced', 'OutOfSync', 'Healthy', 'Progressing', 'Degraded', 'Missing', 'Idle', 'WaitingApproval', 'Promoting', 'Failed']) {
      expect(Object.keys(en.status)).toContain(s)
    }
  })
})

describe('language switching', () => {
  it.each([
    ['pt-BR', 'Aplicações'],
    ['es', 'Aplicaciones'],
    ['en', 'Applications'],
  ])('shows the %s translation once selected', async (code, applications) => {
    await i18n.changeLanguage(code)
    expect(i18n.language).toBe(code)
    expect(i18n.t('nav.applications')).toBe(applications)
  })

  it.each([
    ['pt', 'pt-BR'],
    ['pt-PT', 'pt-BR'],
    ['pt-BR', 'pt-BR'],
    ['es-MX', 'es'],
    ['en-GB', 'en'],
  ])('maps the browser language %s to %s', (browser, expected) => {
    expect(normalizeLanguage(browser)).toBe(expected)
  })
})
