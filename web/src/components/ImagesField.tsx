import { useTranslation } from 'react-i18next'
import type { ImageUpdate } from '../types'
import { Icon } from './Icon'
import { SelectInput } from './SelectInput'

/** One watched image as the form holds it. The password is only typed: a saved one is never sent back. */
export interface ImageForm {
  image: ImageUpdate
  username: string
  password: string
  removeCredential: boolean
}

export const fromImage = (image: ImageUpdate): ImageForm => ({ image, username: '', password: '', removeCredential: false })

const blank = (n: number): ImageForm => fromImage({
  name: n === 0 ? 'app' : `app-${n + 1}`, repository: '', policy: { semver: '>=1.0.0' }, write: { file: 'image.yaml', key: 'image.tag', value: 'Tag' },
})

/** The images a pipeline watches, to start by itself when a new version is published. */
export function ImagesField({ value, onChange, fileLayout }: { value: ImageForm[]; onChange: (v: ImageForm[]) => void; fileLayout: boolean }) {
  const { t } = useTranslation()
  const set = (i: number, patch: Partial<ImageForm>) => onChange(value.map((f, j) => (j === i ? { ...f, ...patch } : f)))
  const setImage = (i: number, patch: Partial<ImageUpdate>) => set(i, { image: { ...value[i].image, ...patch } })

  return (
    <div className="field">
      <span>{t('pipelines.images.title')}</span>
      <small className="muted">{t('pipelines.images.hint')}</small>
      {value.map((f, i) => {
        const img = f.image
        const kind = img.policy.pattern !== undefined ? 'pattern' : 'semver'
        const saved = Boolean(img.secretRef)
        const text = (label: string, current: string, change: (v: string) => void, extra: React.InputHTMLAttributes<HTMLInputElement> = {}) => (
          <label className="field">
            <span>{label}</span>
            <input aria-label={`${label} ${img.name}`} value={current} onChange={(e) => change(e.target.value)} autoCapitalize="none" spellCheck={false} {...extra} />
          </label>
        )
        return (
          <fieldset key={i} className="rolebox">
            <legend className="sr-only">{img.name}</legend>
            <div className="rolebox__head">
              <input aria-label={t('pipelines.images.name')} placeholder={t('pipelines.images.name')} value={img.name} required maxLength={40} autoCapitalize="none" spellCheck={false} onChange={(e) => setImage(i, { name: e.target.value })} />
              <button type="button" className="icon-tab" data-tip={t('pipelines.images.remove')} aria-label={`${t('pipelines.images.remove')}: ${img.name}`} onClick={() => onChange(value.filter((_, j) => j !== i))}><Icon name="trash" size={14} /></button>
            </div>
            {text(t('pipelines.images.repository'), img.repository, (repository) => setImage(i, { repository }), { required: true, placeholder: 'ghcr.io/acme/api' })}
            <div className="fields fields--2">
              {text(t('pipelines.images.username'), f.username, (username) => set(i, { username }), { autoComplete: 'off', required: f.password !== '' })}
              {text(t('pipelines.images.password'), f.password, (password) => set(i, { password }), {
                type: 'password', autoComplete: 'new-password', maxLength: 2048,
                placeholder: saved && !f.removeCredential ? t('pipelines.images.passwordKept') : '',
              })}
            </div>
            <small className="muted">{t('pipelines.images.credentialHint')}</small>
            {saved && (
              <label className="check">
                <input type="checkbox" checked={f.removeCredential} onChange={(e) => set(i, { removeCredential: e.target.checked })} />
                <span>{t('pipelines.images.removeCredential')}</span>
              </label>
            )}
            <div className="fields fields--2">
              <div className="field">
                <span>{t('pipelines.images.policy')}</span>
                <SelectInput
                  label={`${t('pipelines.images.policy')} ${img.name}`} value={kind}
                  onChange={(v) => setImage(i, { policy: v === 'pattern' ? { pattern: '^main-(\\d+)$' } : { semver: '>=1.0.0' } })}
                  options={[{ value: 'semver', label: t('pipelines.images.semver') }, { value: 'pattern', label: t('pipelines.images.pattern') }]}
                />
              </div>
              {text(t(`pipelines.images.${kind}Value`), img.policy[kind] ?? '', (v) => setImage(i, { policy: { [kind]: v } }), { required: true })}
            </div>
            {!fileLayout && text(t('pipelines.images.file'), img.write.file ?? '', (file) => setImage(i, { write: { ...img.write, file } }), { required: true, placeholder: 'image.yaml' })}
            <div className="fields fields--2">
              {text(t('pipelines.images.key'), img.write.key, (key) => setImage(i, { write: { ...img.write, key } }), { required: true, placeholder: 'image.tag' })}
              <div className="field">
                <span>{t('pipelines.images.value')}</span>
                <SelectInput
                  label={`${t('pipelines.images.value')} ${img.name}`} value={img.write.value ?? 'Tag'}
                  onChange={(v) => setImage(i, { write: { ...img.write, value: v as 'Tag' | 'Image' | 'Digest' } })}
                  options={(['Tag', 'Image', 'Digest'] as const).map((v) => ({ value: v, label: t(`pipelines.images.value${v}`) }))}
                />
              </div>
            </div>
          </fieldset>
        )
      })}
      <div className="destrow">
        <button type="button" className="btn btn--small addbtn" onClick={() => onChange([...value, blank(value.length)])}>
          <Icon name="plus" size={14} />{t('pipelines.images.add')}
        </button>
      </div>
    </div>
  )
}
