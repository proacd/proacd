import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useOutletContext } from 'react-router-dom'
import { api } from '../api'
import { Empty, ErrorBox, Loading } from '../components/State'
import { useToast } from '../components/Toast'
import type { NotificationEvent, ProjectNotification } from '../types'
import type { ProjectContext } from './ProjectDetail'

const events: NotificationEvent[] = ['approval', 'failure', 'deployed']

/** What each channel the project may use is told about. */
export function ProjectNotifications() {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const toast = useToast()
  const { project, canEdit } = useOutletContext<ProjectContext>()
  const { name, namespace } = project.metadata
  const q = useQuery({ queryKey: ['channels'], queryFn: api.channels })
  const [changed, setChanged] = useState<ProjectNotification[] | null>(null)
  const chosen = changed ?? project.spec.notifications ?? []
  const mine = (q.data ?? []).filter((c) => c.projects.includes(name))
  const save = useMutation({
    mutationFn: () => api.updateProjectNotifications(namespace ?? '', name, chosen.filter((n) => mine.some((c) => c.name === n.channel))),
    onSuccess: async () => {
      await qc.invalidateQueries({ queryKey: ['projects'] })
      setChanged(null)
      toast(t('notify.saved'))
    },
  })
  const toggle = (channel: string, event: NotificationEvent, on: boolean) => {
    const before = chosen.find((n) => n.channel === channel)?.events ?? []
    const next = { channel, events: on ? [...before, event] : before.filter((e) => e !== event) }
    setChanged([...chosen.filter((n) => n.channel !== channel), next])
  }

  if (!canEdit) return <div className="panel"><Empty title={t('notify.onlyAdmins')} /></div>
  if (q.isLoading) return <Loading />
  if (q.isError) return <ErrorBox error={q.error} onRetry={() => void q.refetch()} />
  if (mine.length === 0) return <div className="panel"><Empty title={t('notify.noChannel')}>{t('notify.noChannelHint')}</Empty></div>

  return (
    <>
      {save.isError && <ErrorBox error={save.error} />}
      <div className="cards cards--wide">
        {mine.map((c) => (
          <article key={c.name} className="panel cluster">
            <h2 className="cluster__name">{c.name}</h2>
            <fieldset className="field field--group">
              <legend className="sr-only">{c.name}</legend>
              {events.map((e) => (
                <label key={e} className="check">
                  <input type="checkbox" checked={chosen.some((n) => n.channel === c.name && n.events.includes(e))} onChange={(ev) => toggle(c.name, e, ev.target.checked)} />
                  <span>{t(`notify.event.${e}`)}<br /><small className="muted">{t(`notify.eventHint.${e}`)}</small></span>
                </label>
              ))}
            </fieldset>
          </article>
        ))}
      </div>
      <div><button className="btn btn--primary" disabled={!changed || save.isPending} onClick={() => save.mutate()}>{t('common.save')}</button></div>
    </>
  )
}
