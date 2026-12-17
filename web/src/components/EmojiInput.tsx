import { EmojiPicker } from 'frimousse'
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

interface Props {
  value: string
  onChange: (next: string) => void
  /** What the field is called: read by assistive technology. */
  label: string
  maxLength?: number
}

// The picker speaks the language of the interface. The data of each language is served by the hub (/emoji).
const dataLanguage = (language: string) => (language.startsWith('pt') ? 'pt' : language.startsWith('es') ? 'es' : 'en')

/** A field for an emoji: type or paste one, or open the picker and search for it. */
export function EmojiInput({ value, onChange, label, maxLength = 16 }: Props) {
  const { t, i18n } = useTranslation()
  const [open, setOpen] = useState(false)
  const root = useRef<HTMLDivElement>(null)

  useEffect(() => {
    if (!open) return
    const away = (e: MouseEvent) => { if (!root.current?.contains(e.target as Node)) setOpen(false) }
    const escape = (e: KeyboardEvent) => { if (e.key === 'Escape') { e.stopPropagation(); setOpen(false) } }
    document.addEventListener('mousedown', away)
    document.addEventListener('keydown', escape, true)
    return () => {
      document.removeEventListener('mousedown', away)
      document.removeEventListener('keydown', escape, true)
    }
  }, [open])

  return (
    <div className="emoji" ref={root}>
      <span className="emoji__row">
        <button
          type="button" className="emoji__pick" aria-haspopup="dialog" aria-expanded={open}
          data-tip={t('emoji.choose')} aria-label={t('emoji.choose')} onClick={() => setOpen(!open)}
        >
          {value ? <span aria-hidden="true">{value}</span> : <span className="muted" aria-hidden="true">☺</span>}
        </button>
        <input value={value} onChange={(e) => onChange(e.target.value)} maxLength={maxLength} aria-label={label} />
        {value && (
          <button type="button" className="icon-tab" data-tip={t('emoji.clear')} aria-label={t('emoji.clear')} onClick={() => onChange('')}>×</button>
        )}
      </span>
      {open && (
        <div className="emoji__pop" role="dialog" aria-label={t('emoji.choose')}>
          <EmojiPicker.Root
            className="emojipicker" locale={dataLanguage(i18n.language)} columns={8}
            emojibaseUrl="/emoji"
            onEmojiSelect={({ emoji }) => { onChange(emoji); setOpen(false) }}
          >
            <EmojiPicker.Search className="emojipicker__search" placeholder={t('emoji.search')} aria-label={t('emoji.search')} autoFocus />
            <EmojiPicker.Viewport className="emojipicker__viewport">
              <EmojiPicker.Loading className="emojipicker__note">{t('emoji.loading')}</EmojiPicker.Loading>
              <EmojiPicker.Empty className="emojipicker__note">{t('emoji.empty')}</EmojiPicker.Empty>
              <EmojiPicker.List
                className="emojipicker__list"
                components={{
                  CategoryHeader: ({ category, ...props }) => <div className="emojipicker__cat" {...props}>{category.label}</div>,
                  Row: ({ children, ...props }) => <div className="emojipicker__row" {...props}>{children}</div>,
                  Emoji: ({ emoji, ...props }) => <button type="button" className="emojipicker__emoji" {...props}>{emoji.emoji}</button>,
                }}
              />
            </EmojiPicker.Viewport>
          </EmojiPicker.Root>
        </div>
      )}
    </div>
  )
}
