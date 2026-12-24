import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { api } from '../api'
import { environmentRank } from '../units'
import { Dialog } from './Dialog'
import { SelectInput } from './SelectInput'
import { useToast } from './Toast'

/**
 * Creates an application managed by ProaCD: the templates stay in its repository, the values and the version of
 * each environment are kept in the configuration repository, and a version goes from one environment to the next.
 */
export function ServiceDialog({ onClose }: { onClose: () => void }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const toast = useToast()
  const me = useQuery({ queryKey: ['me'], queryFn: api.me })
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects })
  const environments = useQuery({ queryKey: ['environments'], queryFn: api.environments })
  const repositories = useQuery({ queryKey: ['repositories'], queryFn: api.repositories })
  const config = useQuery({ queryKey: ['config-repository'], queryFn: api.configRepository })

  const [name, setName] = useState('')
  const [projectKey, setProjectKey] = useState('')
  const [repository, setRepository] = useState('')
  const [path, setPath] = useState('')
  const [branch, setBranch] = useState('')
  const [image, setImage] = useState('')
  const [tag, setTag] = useState('')
  const [values, setValues] = useState('')
  const [off, setOff] = useState<string[]>([])
  const [envValues, setEnvValues] = useState<Record<string, string>>({})
  const [follow, setFollow] = useState(true)
  const [semver, setSemver] = useState('')
  const [automated, setAutomated] = useState(true)

  const manageable = (projects.data ?? []).filter((p) =>
    me.data?.admin || me.data?.projects.some((m) => m.name === p.metadata.name && m.permissions.includes('admin')))
  const project = projectKey || (manageable.length === 1 ? manageable[0].metadata.name : '')
  // In the order a version goes through them.
  const envs = (environments.data ?? []).filter((e) => e.spec.project === project).map((e) => e.metadata.name)
    .sort((a, b) => environmentRank(a) - environmentRank(b) || a.localeCompare(b))
  const chosen = envs.filter((e) => !off.includes(e))
  const repoNames = (repositories.data ?? []).filter((r) => (!r.type || r.type === 'git') && r.name !== config.data?.name).map((r) => r.name)

  const create = useMutation({
    mutationFn: () => api.createService({
      name: name.trim(), project, image: image.trim(), tag: tag.trim(), values, automated, follow,
      source: { repository, path: path.trim() || undefined, branch: branch.trim() || undefined },
      policy: follow && semver.trim() ? { semver: semver.trim() } : undefined,
      environments: chosen.map((e) => ({ environment: e, values: envValues[e] ?? '' })),
    }),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ['applications'] })
      void qc.invalidateQueries({ queryKey: ['pipelines'] })
      toast(t('managed.created', { name: name.trim() }))
      onClose()
    },
  })

  const text = (label: string, value: string, set: (v: string) => void, placeholder: string, required = false, hint = '') => (
    <label className="field">
      <span>{label}</span>
      <input value={value} onChange={(e) => set(e.target.value)} required={required} placeholder={placeholder} spellCheck={false} autoCapitalize="none" />
      {hint && <small className="muted">{hint}</small>}
    </label>
  )

  return (
    <Dialog wide busy={create.isPending} error={create.error} onClose={onClose} onSubmit={() => chosen.length > 0 && repository !== '' && create.mutate()}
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
      </div>
      <div className="fields fields--3">
        <div className="field">
          <span>{t('managed.repository')}</span>
          <SelectInput label={t('managed.repository')} value={repository} onChange={setRepository} required
            placeholder={t('pipelines.form.chooseRepository')} options={repoNames.map((r) => ({ value: r, label: r }))} />
        </div>
        {text(t('managed.folder'), path, setPath, 'proacd')}
        {text(t('managed.branch'), branch, setBranch, 'main')}
      </div>
      <div className="fields fields--2">
        {text(t('managed.image'), image, setImage, 'ghcr.io/acme/api', true)}
        {text(t('managed.tag'), tag, setTag, '1.0.0', true)}
      </div>
      <label className="field">
        <span>{t('managed.valuesCommon')}</span>
        <textarea className="mono" rows={5} value={values} onChange={(e) => setValues(e.target.value)} placeholder="port: 8080" spellCheck={false} />
        <small className="muted">{t('managed.valuesCommonHint')}</small>
      </label>
      <fieldset className="field field--group">
        <legend>{t('managed.environments')}</legend>
        {project && envs.length === 0 && <p className="muted">{t('managed.noEnvironments')}</p>}
        {envs.map((e) => (
          <div key={e} className="field">
            <label className="check">
              <input type="checkbox" checked={!off.includes(e)} onChange={(ev) => setOff(ev.target.checked ? off.filter((x) => x !== e) : [...off, e])} />
              <span>{e}</span>
            </label>
            {!off.includes(e) && (
              <textarea className="mono" rows={2} value={envValues[e] ?? ''} aria-label={t('managed.valuesEnvironment', { environment: e })} spellCheck={false}
                placeholder={t('managed.valuesEnvironment', { environment: e })} onChange={(ev) => setEnvValues({ ...envValues, [e]: ev.target.value })} />
            )}
          </div>
        ))}
      </fieldset>
      <label className="check"><input type="checkbox" checked={follow} onChange={(e) => setFollow(e.target.checked)} /><span>{t('managed.follow')}</span></label>
      {follow && text(t('managed.policy'), semver, setSemver, '>=0.0.0', false, t('managed.policyHint'))}
      <label className="check"><input type="checkbox" checked={automated} onChange={(e) => setAutomated(e.target.checked)} /><span>{t('managed.automated')}</span></label>
    </Dialog>
  )
}
