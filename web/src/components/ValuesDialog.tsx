import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { api } from '../api'
import type { Application, ServiceValues } from '../types'
import { paramName, toParams } from '../yamlParams'
import { Dialog } from './Dialog'
import { ErrorBox, Loading } from './State'
import { useToast } from './Toast'
import { ValuesField } from './ValuesField'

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
  const field = (key: 'environment' | 'release' | 'common', label: string, hint: string, suggestions?: string[]) => (
    <ValuesField label={label} hint={hint} value={values[key]} suggestions={suggestions} onChange={(v) => setValues((old) => ({ ...old, [key]: v }))} />
  )
  // What all environments share is what one of them is likely to change.
  const shared = (toParams(values.common) ?? []).map((p) => paramName(p.path))
  return (
    <Dialog wide busy={save.isPending} error={save.error} onClose={onClose} onSubmit={() => save.mutate()}
      title={t('managed.valuesTitle', { name })} submitLabel={t('common.save')}>
      {field('environment', t('managed.valuesEnvironment', { environment }), t('managed.valuesEnvironmentHint'), shared)}
      {field('release', t('managed.valuesRelease'), t('managed.valuesReleaseHint'))}
      {field('common', t('managed.valuesCommon'), t('managed.valuesCommonHint'))}
    </Dialog>
  )
}
