import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { api } from '../api'
import { Dialog } from './Dialog'
import { SelectInput } from './SelectInput'
import { useToast } from './Toast'

/** Reads lines of NAME=value. A line without "=" is a variable with no value. */
export function parseEnv(text: string): Record<string, string> {
  const out: Record<string, string> = {}
  for (const line of text.split('\n')) {
    if (!line.trim()) continue
    const at = line.indexOf('=')
    out[(at < 0 ? line : line.slice(0, at)).trim()] = at < 0 ? '' : line.slice(at + 1)
  }
  return out
}

/** Creates a web service from the chart of ProaCD: a form, and ProaCD writes the files. */
export function ServiceDialog({ onClose }: { onClose: () => void }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const toast = useToast()
  const me = useQuery({ queryKey: ['me'], queryFn: api.me })
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects })
  const environments = useQuery({ queryKey: ['environments'], queryFn: api.environments })

  const [name, setName] = useState('')
  const [projectKey, setProjectKey] = useState('')
  const [image, setImage] = useState('')
  const [tag, setTag] = useState('')
  const [port, setPort] = useState('8080')
  const [env, setEnv] = useState('')
  const [off, setOff] = useState<string[]>([])
  const [replicas, setReplicas] = useState<Record<string, string>>({})
  const [domains, setDomains] = useState<Record<string, string>>({})
  const [automated, setAutomated] = useState(true)

  const manageable = (projects.data ?? []).filter((p) =>
    me.data?.admin || me.data?.projects.some((m) => m.name === p.metadata.name && m.permissions.includes('admin')))
  const project = projectKey || (manageable.length === 1 ? manageable[0].metadata.name : '')
  const envs = (environments.data ?? []).filter((e) => e.spec.project === project).map((e) => e.metadata.name)
  const chosen = envs.filter((e) => !off.includes(e))

  const create = useMutation({
    mutationFn: () => api.createService({
      name: name.trim(), project, image: image.trim(), tag: tag.trim(), port: Number(port), env: parseEnv(env), automated,
      environments: chosen.map((e) => ({ environment: e, replicas: Number(replicas[e] ?? 1), domain: domains[e]?.trim() || undefined })),
    }),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ['applications'] })
      toast(t('managed.created', { name: name.trim() }))
      onClose()
    },
  })

  return (
    <Dialog wide busy={create.isPending} error={create.error} onClose={onClose} onSubmit={() => chosen.length > 0 && create.mutate()}
      title={t('managed.newTitle')} submitLabel={t('apps.form.create')}>
      <p className="muted">{t('managed.newIntro')}</p>
      <div className="fields fields--2">
        <div className="field">
          <span>{t('apps.form.project')}</span>
          <SelectInput label={t('apps.form.project')} value={project} onChange={setProjectKey} required placeholder={t('apps.form.chooseProject')}
            options={manageable.map((p) => ({ value: p.metadata.name, label: p.metadata.name }))} />
        </div>
        <label className="field">
          <span>{t('apps.form.name')}</span>
          <input value={name} onChange={(e) => setName(e.target.value)} required maxLength={40} pattern="[a-z]([\-a-z0-9]*[a-z0-9])?" autoCapitalize="none" spellCheck={false} />
        </label>
        <label className="field">
          <span>{t('managed.image')}</span>
          <input value={image} onChange={(e) => setImage(e.target.value)} required placeholder="ghcr.io/acme/api" spellCheck={false} autoCapitalize="none" />
        </label>
        <label className="field">
          <span>{t('managed.tag')}</span>
          <input value={tag} onChange={(e) => setTag(e.target.value)} required placeholder="1.0.0" spellCheck={false} autoCapitalize="none" />
        </label>
        <label className="field">
          <span>{t('managed.port')}</span>
          <input type="number" min={1} max={65535} value={port} onChange={(e) => setPort(e.target.value)} required />
        </label>
      </div>
      <label className="field">
        <span>{t('managed.env')}</span>
        <textarea className="mono" rows={3} value={env} onChange={(e) => setEnv(e.target.value)} placeholder="LOG_LEVEL=info" spellCheck={false} />
        <small className="muted">{t('managed.envHint')}</small>
      </label>
      <fieldset className="field field--group">
        <legend>{t('managed.environments')}</legend>
        {project && envs.length === 0 && <p className="muted">{t('managed.noEnvironments')}</p>}
        {envs.map((e) => (
          <div key={e} className="fields fields--3">
            <label className="check">
              <input type="checkbox" checked={!off.includes(e)} onChange={(ev) => setOff(ev.target.checked ? off.filter((x) => x !== e) : [...off, e])} />
              <span>{e}</span>
            </label>
            <label className="field">
              <span>{t('managed.replicas')}</span>
              <input type="number" min={0} max={100} value={replicas[e] ?? '1'} disabled={off.includes(e)} aria-label={`${t('managed.replicas')} ${e}`}
                onChange={(ev) => setReplicas({ ...replicas, [e]: ev.target.value })} />
            </label>
            <label className="field">
              <span>{t('managed.domain')}</span>
              <input value={domains[e] ?? ''} disabled={off.includes(e)} aria-label={`${t('managed.domain')} ${e}`} placeholder={t('managed.domainNone')} spellCheck={false} autoCapitalize="none"
                onChange={(ev) => setDomains({ ...domains, [e]: ev.target.value })} />
            </label>
          </div>
        ))}
      </fieldset>
      <label className="check"><input type="checkbox" checked={automated} onChange={(e) => setAutomated(e.target.checked)} /><span>{t('managed.automated')}</span></label>
    </Dialog>
  )
}
