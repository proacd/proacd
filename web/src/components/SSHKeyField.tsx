import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { api } from '../api'
import { Icon } from './Icon'
import { SelectInput } from './SelectInput'

/** Chooses a saved key for an SSH address, or none to type one on the form. */
export function SSHKeyField({ value, onChange, onNew }: { value: string; onChange: (name: string) => void; onNew: () => void }) {
  const { t } = useTranslation()
  const keys = useQuery({ queryKey: ['ssh-keys'], queryFn: api.sshKeys, retry: false })
  return (
    <div className="field">
      <span>{t('sshKeys.saved_key')}</span>
      <SelectInput
        label={t('sshKeys.saved_key')} value={value} onChange={onChange}
        options={[{ value: '', label: t('sshKeys.typeHere') }, ...(keys.data ?? []).map((k) => ({ value: k.name, label: k.name }))]}
      />
      <button type="button" className="btn btn--small addbtn" onClick={onNew}>
        <Icon name="plus" size={14} />{t('sshKeys.new')}
      </button>
    </div>
  )
}
