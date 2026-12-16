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

void i18n
  .use(LanguageDetector)
  .use(initReactI18next)
  .init({
    resources,
    fallbackLng: 'en',
    supportedLngs: ['en', 'pt-BR', 'es'],
    // "pt" and "pt-PT" browsers get the Brazilian translation, the only Portuguese one.
    nonExplicitSupportedLngs: true,
    interpolation: { escapeValue: false },
    detection: { caches: ['localStorage'], lookupLocalStorage: 'proacd.lang' },
  })

export default i18n
