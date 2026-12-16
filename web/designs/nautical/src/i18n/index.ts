import i18n from 'i18next'
import LanguageDetector from 'i18next-browser-languagedetector'
import { initReactI18next } from 'react-i18next'
import en from './en.json'
import es from './es.json'
import ptBR from './pt-BR.json'

export const languages = [
  { code: 'en', label: 'English' },
  { code: 'pt-BR', label: 'Português (Brasil)' },
  { code: 'es', label: 'Español' },
] as const

export const resources = {
  en: { translation: en },
  'pt-BR': { translation: ptBR },
  es: { translation: es },
}

// What a browser reports ("pt", "pt-PT", "es-MX", "en-GB") becomes one of the languages above.
// supportedLngs cannot do this: with region codes in it, nonExplicitSupportedLngs makes i18next
// reject "pt-BR" itself.
export function normalizeLanguage(lng: string): string {
  const base = lng.toLowerCase().split('-')[0]
  if (base === 'pt') return 'pt-BR'
  if (base === 'es') return 'es'
  return base === 'en' ? 'en' : lng
}

void i18n
  .use(LanguageDetector)
  .use(initReactI18next)
  .init({
    resources,
    fallbackLng: 'en',
    supportedLngs: ['en', 'pt-BR', 'es'],
    interpolation: { escapeValue: false },
    detection: {
      caches: ['localStorage'],
      lookupLocalStorage: 'proacd.lang',
      convertDetectedLanguage: normalizeLanguage,
    },
  })

export default i18n
