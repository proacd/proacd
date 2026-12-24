import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { api } from '../api'
import type { Application, ServiceValues } from '../types'
import { Dialog } from './Dialog'
import { ErrorBox, Loading } from './State'
import { useToast } from './Toast'

/** Edits the values of an application ProaCD manages; saving is a commit. */
export function ValuesDialog({ app, onClose }: { app: Application; onClose: () => void }) {
  const { t } = useTranslation()
  const { namespace, name } = app.metadata
  // Read once per opening: a refetch in the middle of typing would be lost or, worse, silently accepted.
  const q = useQuery({ queryKey: ['values', namespace, name], queryFn: () => api.values(namespace, name), gcTime: 0, staleTime: Infinity, refetchOnWindowFocus: false, refetchInterval: false })
  if (q.data) return <Editor app={app} initial={q.data} onClose={onClose} />
  return (
    <Dialog wide title={t('managed.valuesTitle', { name })} onClose={onClose}>
      {q.isError ? <ErrorBox error={q.error} onRetry={() => void q.refetch()} /> : <Loading />}
    </Dialog>
  )
}

function Editor({ app, initial, onClose }: { app: Application; initial: ServiceValues; onClose: () => void }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const toast = useToast()
  const { namespace, name } = app.metadata
  const [values, setValues] = useState(initial)
  const environment = app.spec.environment ?? ''
  const save = useMutation({
    mutationFn: () => api.saveValues(namespace, name, values),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ['application', namespace, name] })
      toast(t('managed.saved'))
      onClose()
    },
  })
  const field = (key: 'environment' | 'release' | 'common', label: string, hint: string, rows: number) => (
    <label className="field">
      <span>{label}</span>
      <textarea className="mono" rows={rows} value={values[key]} onChange={(e) => setValues({ ...values, [key]: e.target.value })} spellCheck={false} />
      <small className="muted">{hint}</small>
    </label>
  )
  return (
    <Dialog wide busy={save.isPending} error={save.error} onClose={onClose} onSubmit={() => save.mutate()}
      title={t('managed.valuesTitle', { name })} submitLabel={t('common.save')}>
      {field('environment', t('managed.valuesEnvironment', { environment }), t('managed.valuesEnvironmentHint'), 5)}
      {field('release', t('managed.valuesRelease'), t('managed.valuesReleaseHint'), 3)}
      {field('common', t('managed.valuesCommon'), t('managed.valuesCommonHint'), 10)}
    </Dialog>
  )
}
