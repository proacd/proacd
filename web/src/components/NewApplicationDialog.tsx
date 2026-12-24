import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'
import { Dialog } from './Dialog'
import { Icon } from './Icon'

/** The first step of a new application: who keeps its configuration. */
export function NewApplicationDialog({ connected, onRepository, onManaged, onClose }: {
  /** Whether the hub has a configuration repository, which managed applications need. */
  connected: boolean
  onRepository: () => void
  onManaged: () => void
  onClose: () => void
}) {
  const { t } = useTranslation()
  return (
    <Dialog title={t('apps.form.newTitle')} onClose={onClose}>
      <div className="choices">
        <button type="button" className="choice" disabled={!connected} onClick={onManaged}>
          <Icon name="layers" size={20} />
          <strong>{t('newApp.managed')}</strong>
          <span className="muted">{t('newApp.managedText')}</span>
        </button>
        <button type="button" className="choice" onClick={onRepository}>
          <Icon name="folder" size={20} />
          <strong>{t('newApp.repository')}</strong>
          <span className="muted">{t('newApp.repositoryText')}</span>
        </button>
      </div>
      {!connected && (
        <p className="muted">{t('newApp.notConnected')} <Link to="/repositories">{t('newApp.connect')}</Link></p>
      )}
    </Dialog>
  )
}
