import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { api } from '../api'
import type { Application } from '../types'
import { environmentRank, type Unit } from '../units'
import { Dialog } from './Dialog'
import { SelectInput } from './SelectInput'
import { useToast } from './Toast'
import { ValuesField } from './ValuesField'

/** Takes a managed application to one more environment of its project. */
export function AddEnvironmentDialog({ unit, current, available, onClose }: {
  unit: Unit
  current: Application
  /** The environments of the project the application is not in yet. */
  available: string[]
  onClose: () => void
}) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const toast = useToast()
  const stages = unit.pipeline?.spec.stages ?? []
  // Where it usually goes: after the last stage that comes no later than it.
  const usual = (environment: string) => stages.filter((s) => environmentRank(s.environment) <= environmentRank(environment)).at(-1)?.name ?? ''

  const [environment, setEnvironment] = useState(available.length === 1 ? available[0] : '')
  const [place, setPlace] = useState<string>()
  const [values, setValues] = useState('')
  const after = place ?? usual(environment)
  const from = stages.length === 0
    ? current.spec.environment
    : (stages.find((s) => s.name === after) ?? stages[0]).environment

  const add = useMutation({
    mutationFn: () => api.addEnvironment(current.metadata.namespace, current.metadata.name, { environment, after: after || undefined, values }),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ['applications'] })
      void qc.invalidateQueries({ queryKey: ['pipelines'] })
      toast(t('unit.added', { name: unit.name, environment }))
      onClose()
    },
  })

  return (
    <Dialog wide title={t('unit.addTitle', { name: unit.name })} submitLabel={t('unit.add')} busy={add.isPending} error={add.error}
      onClose={onClose} onSubmit={() => environment !== '' && add.mutate()}>
      <div className="fields fields--2">
        <div className="field">
          <span>{t('unit.environment')}</span>
          <SelectInput label={t('unit.environment')} value={environment} required placeholder={t('unit.chooseEnvironment')}
            onChange={(v) => { setEnvironment(v); setPlace(undefined) }} options={available.map((e) => ({ value: e, label: e }))} />
        </div>
        {stages.length > 0 && (
          <div className="field">
            <span>{t('unit.place')}</span>
            <SelectInput label={t('unit.place')} value={after} onChange={setPlace}
              options={[{ value: '', label: t('unit.placeFirst') }, ...stages.map((s) => ({ value: s.name, label: t('unit.placeAfter', { stage: s.name }) }))]} />
          </div>
        )}
      </div>
      {environment && (
        <>
          <p className="muted">{t('unit.startsWith', { environment: from })}</p>
          <ValuesField label={t('managed.valuesEnvironment', { environment })} value={values} onChange={setValues} />
        </>
      )}
    </Dialog>
  )
}
