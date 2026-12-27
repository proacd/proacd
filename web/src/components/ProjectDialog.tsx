import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useNavigate } from 'react-router-dom'
import { api } from '../api'
import type { Project, ProjectRole } from '../types'
import { ChipsInput } from './ChipsInput'
import { Dialog } from './Dialog'
import { EmojiInput } from './EmojiInput'
import { Icon } from './Icon'
import { RepositoryDialog } from './RepositoryDialog'
import { SelectInput } from './SelectInput'
import { useToast } from './Toast'

const PERMISSIONS = ['view', 'sync', 'promote', 'approve', 'admin'] as const
type Destination = { cluster: string; namespace: string }

interface Props {
  /** The project being edited; without it the dialog creates one. */
  project?: Project
  /** An administrator of the hub: the only one who changes repositories and destinations, and who creates or deletes. */
  hubAdmin: boolean
  namespace?: string
  /** Told the project that was just created, by a form that opened this dialog: the person stays on that form. */
  onCreated?: (created: Project) => void
  onClose: () => void
}

/** Creates a project, or changes its description, look, repositories, destinations and roles. */
export function ProjectDialog({ project, hubAdmin, namespace: given, onCreated, onClose }: Props) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const toast = useToast()
  const navigate = useNavigate()
  const spec = project?.spec
  const [name, setName] = useState(project?.metadata.name ?? '')
  const [description, setDescription] = useState(spec?.description ?? '')
  const [icon, setIcon] = useState(spec?.display?.icon ?? '')
  const [iconURL, setIconURL] = useState(spec?.display?.iconURL ?? '')
  const [color, setColor] = useState(spec?.display?.color ?? '')
  const [repos, setRepos] = useState(spec?.sourceRepositories ?? [])
  const [images, setImages] = useState(spec?.allowedImages ?? [])
  const [destinations, setDestinations] = useState<Destination[]>(
    (spec?.destinations ?? []).map((d) => ({ cluster: d.cluster, namespace: d.namespace ?? '*' })),
  )
  const [roles, setRoles] = useState<ProjectRole[]>(() => (spec?.roles ?? []).map((r) => ({ ...r })))
  const [confirmDelete, setConfirmDelete] = useState(false)
  const [newRepository, setNewRepository] = useState(false)

  const me = useQuery({ queryKey: ['me'], queryFn: api.me })
  // Repositories and clusters are shared by the hub: they live in its namespace, which the hub tells.
  const namespace = given ?? me.data?.hubNamespace
  const inHub = (o: { namespace?: string }) => !namespace || o.namespace === namespace
  const environments = useQuery({ queryKey: ['environments'], queryFn: api.environments })
  const accounts = useQuery({ queryKey: ['hub-users'], queryFn: api.users, enabled: hubAdmin, retry: false })
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects })
  const clusters = useQuery({ queryKey: ['clusters'], queryFn: api.clusters })
  const repositories = useQuery({ queryKey: ['repositories'], queryFn: api.repositories, enabled: hubAdmin, retry: false })
  const envNames = (environments.data ?? []).filter((e) => !project || e.spec.project === project.metadata.name).map((e) => e.metadata.name)
  const groupNames = [...new Set([
    ...(accounts.data ?? []).flatMap((u) => u.groups),
    ...(projects.data ?? []).flatMap((p) => (p.spec.roles ?? []).flatMap((r) => r.groups ?? [])),
  ])].sort()

  // Every cluster the hub knows, the one it runs in, and "all"; a value saved before is kept even if it is none of those.
  const clusterChoices = (current: string) => {
    const names = ['*', 'in-cluster', ...(clusters.data ?? []).filter((c) => inHub(c.metadata)).map((c) => c.metadata.name)]
    return [...new Set(current && !names.includes(current) ? [...names, current] : names)]
      .map((c) => ({ value: c, label: c === '*' ? t('projects.allOption') : c }))
  }

  const done = (message: string) => {
    void qc.invalidateQueries({ queryKey: ['projects'] })
    void qc.invalidateQueries({ queryKey: ['me'] })
    toast(message)
    onClose()
  }
  const buildSpec = (): Project['spec'] => {
    const display = { icon: icon.trim(), iconURL: iconURL.trim(), color: color.trim() }
    return {
      // What this form does not edit (cluster resources) stays as it is.
      ...spec,
      description: description.trim() || undefined,
      display: display.icon || display.iconURL || display.color
        ? { icon: display.icon || undefined, iconURL: display.iconURL || undefined, color: display.color || undefined }
        : undefined,
      sourceRepositories: repos,
      allowedImages: images.length > 0 ? images : undefined,
      destinations: destinations.filter((d) => d.cluster.trim()).map((d) => ({ cluster: d.cluster.trim(), namespace: d.namespace.trim() || '*' })),
      roles: roles.map((r) => ({
        name: r.name.trim(), groups: r.groups ?? [], permissions: r.permissions ?? [],
        environments: (r.environments ?? []).length > 0 ? r.environments : undefined,
      })),
    }
  }
  const save = useMutation({
    mutationFn: () => project
      ? api.updateProject(project.metadata.namespace, project.metadata.name, buildSpec(), project.metadata.resourceVersion)
      : api.createProject(namespace ?? '', name.trim(), buildSpec()),
    onSuccess: (saved) => {
      if (project) return done(t('projects.saved', { name: project.metadata.name }))
      qc.setQueryData<Project[]>(['projects'], (old) => old && [...old, saved])
      done(t('projects.created', { name: saved.metadata.name }))
      if (onCreated) return onCreated(saved)
      navigate(`/projects/${saved.metadata.namespace}/${saved.metadata.name}`)
    },
  })
  const remove = useMutation({
    mutationFn: () => api.deleteProject(project!.metadata.namespace, project!.metadata.name),
    onSuccess: () => { done(t('projects.deleted', { name: project!.metadata.name })); navigate('/projects') },
  })

  const setRole = (i: number, patch: Partial<ProjectRole>) => setRoles(roles.map((r, j) => (j === i ? { ...r, ...patch } : r)))
  const togglePerm = (i: number, p: string) => {
    const has = roles[i].permissions?.includes(p)
    setRole(i, { permissions: has ? roles[i].permissions?.filter((x) => x !== p) : [...(roles[i].permissions ?? []), p] })
  }

  if (confirmDelete && project) {
    return (
      <Dialog
        title={t('projects.deleteTitle', { name: project.metadata.name })} onClose={() => setConfirmDelete(false)}
        onSubmit={() => remove.mutate()} submitLabel={t('common.delete')} danger busy={remove.isPending} error={remove.error}
      >
        <p className="muted">{t('projects.deleteText')}</p>
      </Dialog>
    )
  }

  return (
    <>
    <Dialog
      wide busy={save.isPending} error={save.error} onClose={onClose} onSubmit={() => save.mutate()}
      title={project ? t('projects.editTitle', { name: project.metadata.name }) : t('projects.newTitle')}
      submitLabel={project ? t('common.save') : t('projects.create')}
      extra={project && hubAdmin && (
        <button type="button" className="btn btn--small" onClick={() => setConfirmDelete(true)}><Icon name="trash" size={15} />{t('projects.delete')}</button>
      )}
    >
      {!project && (
        <label className="field">
          <span>{t('projects.name')}</span>
          <input value={name} onChange={(e) => setName(e.target.value)} required maxLength={63} pattern="[a-z0-9]([\-a-z0-9]*[a-z0-9])?" autoCapitalize="none" spellCheck={false} />
          <small className="muted">{t('projects.nameHint')}</small>
        </label>
      )}
      <label className="field">
        <span>{t('projects.description')}</span>
        <input value={description} onChange={(e) => setDescription(e.target.value)} maxLength={300} />
      </label>
      <div className="fields fields--3">
        <label className="field">
          <span>{t('projects.icon')}</span>
          <EmojiInput value={icon} onChange={setIcon} label={t('projects.icon')} />
          <small className="muted">{t('projects.iconHint')}</small>
        </label>
        <label className="field">
          <span>{t('projects.color')}</span>
          <span className="colorrow">
            <input type="color" value={/^#[0-9a-f]{6}$/i.test(color) ? color : '#2f7d6b'} onChange={(e) => setColor(e.target.value)} aria-label={t('projects.color')} />
            <input value={color} onChange={(e) => setColor(e.target.value)} pattern="#[0-9a-fA-F]{6}" placeholder="#rrggbb" maxLength={7} spellCheck={false} />
          </span>
        </label>
        <label className="field">
          <span>{t('projects.iconURL')}</span>
          <input type="url" value={iconURL} onChange={(e) => setIconURL(e.target.value)} pattern="https://.*" placeholder="https://" maxLength={2048} />
          <small className="muted">{t('projects.iconURLHint')}</small>
        </label>
      </div>

      <div className="field">
        <span>{t('projects.repositories')}</span>
        <ChipsInput
          value={repos} onChange={setRepos} label={t('projects.repositories')} placeholder={t('projects.repositoriesPlaceholder')} disabled={!hubAdmin}
          suggestions={['*', ...(repositories.data ?? []).filter((r) => inHub(r)).map((r) => r.name)]} labels={{ '*': t('projects.allOption') }}
        />
        <small className="muted">{hubAdmin ? t('projects.repositoriesHint') : t('projects.hubAdminOnly')}</small>
        {hubAdmin && (
          <button type="button" className="btn btn--small addbtn" onClick={() => setNewRepository(true)}>
            <Icon name="plus" size={14} />{t('repos.newTitle')}
          </button>
        )}
      </div>

      <div className="field">
        <span>{t('projects.images')}</span>
        <ChipsInput value={images} onChange={setImages} label={t('projects.images')} placeholder="ghcr.io/acme/*" disabled={!hubAdmin} suggestions={[]} />
        <small className="muted">{hubAdmin ? t('projects.imagesHint') : t('projects.hubAdminOnly')}</small>
      </div>

      <div className="field">
        <span>{t('projects.destinations')}</span>
        {destinations.map((d, i) => (
          <div key={i} className="destrow">
            <SelectInput
              label={t('projects.cluster')} placeholder={t('projects.chooseCluster')} value={d.cluster} disabled={!hubAdmin}
              options={clusterChoices(d.cluster)}
              onChange={(cluster) => setDestinations(destinations.map((x, j) => (j === i ? { ...x, cluster } : x)))}
            />
            <SelectInput
              creatable label={t('projects.namespace')} placeholder={t('projects.chooseNamespace')} value={d.namespace} disabled={!hubAdmin}
              options={[{ value: '*', label: t('projects.allOption') }]}
              onChange={(ns) => setDestinations(destinations.map((x, j) => (j === i ? { ...x, namespace: ns } : x)))}
            />
            {hubAdmin && (
              <button type="button" className="icon-tab" data-tip={t('projects.removeDestination')} aria-label={t('projects.removeDestination')} onClick={() => setDestinations(destinations.filter((_, j) => j !== i))}>
                <Icon name="x" size={14} />
              </button>
            )}
          </div>
        ))}
        {hubAdmin ? (
          <button type="button" className="btn btn--small addbtn" onClick={() => setDestinations([...destinations, { cluster: '', namespace: '*' }])}>
            <Icon name="plus" size={14} />{t('projects.addDestination')}
          </button>
        ) : (
          <small className="muted">{t('projects.hubAdminOnly')}</small>
        )}
        {hubAdmin && <small className="muted">{t('projects.destinationsHint')}</small>}
      </div>

      <div className="field">
        <span>{t('projects.roles')}</span>
        <small className="muted">{t('projects.rolesHint')}</small>
        {roles.length === 0 && <p className="muted">{t('projects.noRoles')}</p>}
        {roles.map((r, i) => (
          <fieldset key={i} className="rolebox">
            <legend className="sr-only">{r.name || t('projects.rolesTitle')}</legend>
            <div className="rolebox__head">
              <input aria-label={t('projects.roleName')} placeholder={t('projects.roleName')} value={r.name} required maxLength={63} onChange={(e) => setRole(i, { name: e.target.value })} />
              <button type="button" className="icon-tab" data-tip={t('projects.removeRole')} aria-label={`${t('projects.removeRole')}: ${r.name}`} onClick={() => setRoles(roles.filter((_, j) => j !== i))}>
                <Icon name="trash" size={14} />
              </button>
            </div>
            <div className="field">
              <span>{t('projects.roleGroups')}</span>
              <ChipsInput value={r.groups ?? []} onChange={(groups) => setRole(i, { groups })} label={`${t('projects.roleGroups')} ${r.name}`} placeholder={t('projects.roleGroupsPlaceholder')} suggestions={groupNames} />
            </div>
            <div className="field">
              <span>{t('projects.rolePermissions')}</span>
              <div className="perms">
                {PERMISSIONS.map((p) => (
                  <label key={p} className="check">
                    <input type="checkbox" checked={r.permissions?.includes(p) ?? false} onChange={() => togglePerm(i, p)} />
                    <span>{t(`users.perm.${p}`)}</span>
                  </label>
                ))}
              </div>
            </div>
            <div className="field">
              <span>{t('projects.roleEnvironments')}</span>
              <ChipsInput value={r.environments ?? []} onChange={(environments) => setRole(i, { environments })} label={`${t('projects.roleEnvironments')} ${r.name}`} placeholder={t('projects.roleEnvironmentsPlaceholder')} suggestions={envNames} />
              <small className="muted">{t('projects.roleEnvironmentsHint')}</small>
            </div>
          </fieldset>
        ))}
        <button type="button" className="btn btn--small addbtn" onClick={() => setRoles([...roles, { name: '', groups: [], permissions: ['view'] }])}>
          <Icon name="plus" size={14} />{t('projects.addRole')}
        </button>
      </div>
    </Dialog>
    {newRepository && (
      <RepositoryDialog
        namespace={namespace} onClose={() => setNewRepository(false)}
        onCreated={(r) => setRepos((old) => (old.includes('*') || old.includes(r.name) ? old : [...old, r.name]))}
      />
    )}
    </>
  )
}
