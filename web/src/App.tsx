import { Navigate, Route, Routes } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { useAuth } from './auth'
import { Layout } from './components/Layout'
import { Loading } from './components/State'
import { ApplicationDetail } from './pages/ApplicationDetail'
import { Applications } from './pages/Applications'
import { Clusters } from './pages/Clusters'
import { Pipelines } from './pages/Pipelines'

export function App() {
  const { t } = useTranslation()
  const auth = useAuth()

  if (auth.status === 'loading') {
    return <div className="center"><Loading /></div>
  }
  if (auth.status === 'unconfigured') {
    return <div className="center"><p className="error">{t('common.notConfigured')}</p></div>
  }
  if (auth.status === 'error') {
    return <div className="center"><p className="error" role="alert">{t('common.signInFailed', { message: auth.message })}</p></div>
  }

  return (
    <Routes>
      <Route element={<Layout />}>
        <Route index element={<Navigate to="/applications" replace />} />
        <Route path="applications" element={<Applications />} />
        <Route path="applications/:namespace/:name" element={<ApplicationDetail />} />
        <Route path="pipelines" element={<Pipelines />} />
        <Route path="clusters" element={<Clusters />} />
        <Route path="*" element={<Navigate to="/applications" replace />} />
      </Route>
    </Routes>
  )
}
