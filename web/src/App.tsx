import type { ReactNode } from 'react'
import { Navigate, Route, Routes } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { useAuth } from './auth'
import { Login } from './pages/Login'
import { Logo } from './components/Icon'
import { Layout } from './components/Layout'
import { Loading } from './components/State'
import { ApplicationDetail } from './pages/ApplicationDetail'
import { Applications } from './pages/Applications'
import { ApplicationValues } from './pages/ApplicationValues'
import { Clusters } from './pages/Clusters'
import { Notifications } from './pages/Notifications'
import { Overview } from './pages/Overview'
import { PipelineEditor } from './pages/PipelineEditor'
import { Pipelines } from './pages/Pipelines'
import { ProjectDetail, ProjectOverview } from './pages/ProjectDetail'
import { ProjectNotifications } from './pages/ProjectNotifications'
import { ProjectEnvironments, ProjectPipelines } from './pages/ProjectTabs'
import { Projects } from './pages/Projects'
import { Registries } from './pages/Registries'
import { Repositories } from './pages/Repositories'
import { Groups } from './pages/Groups'
import { Users } from './pages/Users'

/** The screen before the app: signing in, or why that did not work. */
function Boot({ children }: { children: ReactNode }) {
  return (
    <div className="centered">
      <div className="centered__box">
        <Logo size={52} />
        {children}
      </div>
    </div>
  )
}

export function App() {
  const { t } = useTranslation()
  const auth = useAuth()

  if (auth.status === 'loading') {
    return <Boot><Loading /></Boot>
  }
  if (auth.status === 'unconfigured') {
    return <Boot><div className="alert alert--warn"><p>{t('common.notConfigured')}</p></div></Boot>
  }
  if (auth.status === 'signedOut') {
    return <Login signIn={auth.signIn} sso={auth.sso} />
  }
  if (auth.status === 'error') {
    return <Boot><div className="alert alert--bad" role="alert"><p>{t('common.signInFailed', { message: auth.message })}</p></div></Boot>
  }

  return (
    <Routes>
      <Route element={<Layout />}>
        <Route index element={<Navigate to="/overview" replace />} />
        <Route path="overview" element={<Overview />} />
        <Route path="applications" element={<Applications />} />
        <Route path="applications/:namespace/:name" element={<ApplicationDetail />} />
        <Route path="pipelines" element={<Pipelines />} />
        <Route path="pipelines/new" element={<PipelineEditor />} />
        <Route path="pipelines/:namespace/:name/edit" element={<PipelineEditor />} />
        <Route path="applications/:namespace/:name/values" element={<ApplicationValues />} />
        <Route path="projects" element={<Projects />} />
        <Route path="projects/:namespace/:name" element={<ProjectDetail />}>
          <Route index element={<ProjectOverview />} />
          <Route path="environments" element={<ProjectEnvironments />} />
          <Route path="pipelines" element={<ProjectPipelines />} />
          <Route path="notifications" element={<ProjectNotifications />} />
        </Route>
        <Route path="clusters" element={<Clusters />} />
        <Route path="repositories" element={<Repositories />} />
        <Route path="registries" element={<Registries />} />
        <Route path="notifications" element={<Notifications />} />
        <Route path="users" element={<Users />} />
        <Route path="groups" element={<Groups />} />
        <Route path="*" element={<Navigate to="/overview" replace />} />
      </Route>
    </Routes>
  )
}
