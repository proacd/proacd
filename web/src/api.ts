import { withApprovals } from './units'
import { endSession, idToken } from './auth'
import type { AgentInstall, Project, Application, Cluster, Me, Pipeline, HubUser, Environment, UserInput, Group, GroupGrant, TreeNode, RepositoryRef, RepositoryInput, PipelineInput, EnvironmentInput, WebhookInfo, ConfigRepository, ConfigRepositoryInput, ServiceInput, ServiceValues, StageChanges, Registry, RegistryInput, Channel, ChannelInput, ProjectNotification, ReleasePlan, DeployWebhook, SSHKey, SSHKeyInput } from './types'

export class ApiError extends Error {
  status: number
  constructor(status: number, message: string) {
    super(message)
    this.status = status
  }
}

async function call<T>(method: string, path: string, body?: unknown): Promise<T> {
  if (import.meta.env.VITE_DEMO) {
    const { demoCall } = await import('./demo')
    try {
      return (await demoCall(method, path)) as T
    } catch (e) {
      throw new ApiError((e as { status?: number }).status ?? 500, (e as Error).message)
    }
  }
  const res = await fetch(path, {
    method,
    headers: {
      Authorization: `Bearer ${await idToken()}`,
      ...(body ? { 'Content-Type': 'application/json' } : {}),
    },
    body: body ? JSON.stringify(body) : undefined,
  })
  const text = await res.text()
  if (res.status === 401) endSession()
  if (!res.ok) {
    let message = text
    try {
      message = (JSON.parse(text) as { error?: string }).error ?? text
    } catch {
      /* the body was not JSON; keep the text */
    }
    throw new ApiError(res.status, message || res.statusText)
  }
  return (text ? JSON.parse(text) : undefined) as T
}

const seg = encodeURIComponent

export const api = {
  me: () => call<Me>('GET', '/api/v1/me'),
  applications: async () => (await call<{ items: Application[] }>('GET', '/api/v1/applications')).items,
  application: (ns: string, name: string) =>
    call<Application>('GET', `/api/v1/namespaces/${seg(ns)}/applications/${seg(name)}`),
  sync: (ns: string, name: string) =>
    call<void>('POST', `/api/v1/namespaces/${seg(ns)}/applications/${seg(name)}/sync`),
  pauseApplication: (ns: string, name: string, paused: boolean) =>
    call<void>('POST', `/api/v1/namespaces/${seg(ns)}/applications/${seg(name)}/pause`, { paused }),
  rollback: (ns: string, name: string, body: { id: number; pauseAutoSync: boolean }) =>
    call<void>('POST', `/api/v1/namespaces/${seg(ns)}/applications/${seg(name)}/rollback`, body),
  createApplication: (ns: string, name: string, spec: Application['spec']) =>
    call<Application>('POST', `/api/v1/namespaces/${seg(ns)}/applications`, { name, spec }),
  updateApplication: (ns: string, name: string, spec: Application['spec'], resourceVersion?: string) =>
    call<Application>('PUT', `/api/v1/namespaces/${seg(ns)}/applications/${seg(name)}`, { spec, resourceVersion }),
  deleteApplication: (ns: string, name: string) => call<void>('DELETE', `/api/v1/namespaces/${seg(ns)}/applications/${seg(name)}`),
  configRepository: () => call<ConfigRepository>('GET', '/api/v1/config-repository'),
  connectConfigRepository: (body: ConfigRepositoryInput) => call<ConfigRepository>('POST', '/api/v1/config-repository', body),
  createService: (body: ServiceInput) => call<{ applications: string[] }>('POST', '/api/v1/config-repository/applications', body),
  deployWebhook: (ns: string, name: string) =>
    call<DeployWebhook>('GET', `/api/v1/namespaces/${seg(ns)}/pipelines/${seg(name)}/deploy-webhook`),
  createDeployWebhook: (ns: string, name: string) =>
    call<DeployWebhook>('POST', `/api/v1/namespaces/${seg(ns)}/pipelines/${seg(name)}/deploy-webhook`),
  deleteDeployWebhook: (ns: string, name: string) =>
    call<void>('DELETE', `/api/v1/namespaces/${seg(ns)}/pipelines/${seg(name)}/deploy-webhook`),
  addEnvironment: (ns: string, name: string, body: { environment: string; after?: string; values: string }) =>
    call<{ application: string }>('POST', `/api/v1/namespaces/${seg(ns)}/applications/${seg(name)}/environments`, body),
  values: (ns: string, name: string) => call<ServiceValues>('GET', `/api/v1/namespaces/${seg(ns)}/applications/${seg(name)}/values`),
  saveValues: (ns: string, name: string, body: ServiceValues) =>
    call<ServiceValues>('PUT', `/api/v1/namespaces/${seg(ns)}/applications/${seg(name)}/values`, body),
  createRepository: (ns: string, body: RepositoryInput) =>
    call<RepositoryRef>('POST', `/api/v1/namespaces/${seg(ns)}/repositories`, body),
  updateRepository: (ns: string, name: string, body: RepositoryInput) =>
    call<RepositoryRef>('PUT', `/api/v1/namespaces/${seg(ns)}/repositories/${seg(name)}`, body),
  createWebhook: (ns: string, name: string) => call<WebhookInfo>('POST', `/api/v1/namespaces/${seg(ns)}/repositories/${seg(name)}/webhook`),
  deleteWebhook: (ns: string, name: string) => call<void>('DELETE', `/api/v1/namespaces/${seg(ns)}/repositories/${seg(name)}/webhook`),
  enableSecrets: (cluster: string) => call<{ application: string }>('POST', `/api/v1/clusters/${seg(cluster)}/addons/external-secrets`),
  disableSecrets: (cluster: string) => call<void>('DELETE', `/api/v1/clusters/${seg(cluster)}/addons/external-secrets`),
  deleteRepository: (ns: string, name: string) => call<void>('DELETE', `/api/v1/namespaces/${seg(ns)}/repositories/${seg(name)}`),
  sshKeys: async () => (await call<{ items: SSHKey[] }>('GET', '/api/v1/ssh-keys')).items,
  createSSHKey: (body: SSHKeyInput) => call<SSHKey>('POST', '/api/v1/ssh-keys', body),
  updateSSHKey: (name: string, body: SSHKeyInput) => call<SSHKey>('PUT', `/api/v1/ssh-keys/${seg(name)}`, body),
  deleteSSHKey: (name: string) => call<void>('DELETE', `/api/v1/ssh-keys/${seg(name)}`),
  registries: async () => (await call<{ items: Registry[] }>('GET', '/api/v1/registries')).items,
  createRegistry: (body: RegistryInput) => call<Registry>('POST', '/api/v1/registries', body),
  updateRegistry: (name: string, body: RegistryInput) => call<Registry>('PUT', `/api/v1/registries/${seg(name)}`, body),
  deleteRegistry: (name: string) => call<void>('DELETE', `/api/v1/registries/${seg(name)}`),
  channels: async () => (await call<{ items: Channel[] }>('GET', '/api/v1/notification-channels')).items,
  createChannel: (body: ChannelInput) => call<Channel>('POST', '/api/v1/notification-channels', body),
  updateChannel: (name: string, body: ChannelInput) => call<Channel>('PUT', `/api/v1/notification-channels/${seg(name)}`, body),
  deleteChannel: (name: string) => call<void>('DELETE', `/api/v1/notification-channels/${seg(name)}`),
  testChannel: (name: string) => call<void>('POST', `/api/v1/notification-channels/${seg(name)}/test`),
  updateProjectNotifications: (ns: string, name: string, notifications: ProjectNotification[]) =>
    call<unknown>('PUT', `/api/v1/namespaces/${seg(ns)}/projects/${seg(name)}/notifications`, { notifications }),
  repositories: async () => (await call<{ items: RepositoryRef[] }>('GET', '/api/v1/repositories')).items,
  createPipeline: (ns: string, body: PipelineInput) => call<Pipeline>('POST', `/api/v1/namespaces/${seg(ns)}/pipelines`, body),
  updatePipeline: (ns: string, name: string, body: PipelineInput) =>
    call<Pipeline>('PUT', `/api/v1/namespaces/${seg(ns)}/pipelines/${seg(name)}`, body),
  deletePipeline: (ns: string, name: string) => call<void>('DELETE', `/api/v1/namespaces/${seg(ns)}/pipelines/${seg(name)}`),
  createEnvironment: (ns: string, body: EnvironmentInput) => call<Environment>('POST', `/api/v1/namespaces/${seg(ns)}/environments`, body),
  updateEnvironment: (ns: string, name: string, body: EnvironmentInput) =>
    call<Environment>('PUT', `/api/v1/namespaces/${seg(ns)}/environments/${seg(name)}`, body),
  deleteEnvironment: (ns: string, name: string) => call<void>('DELETE', `/api/v1/namespaces/${seg(ns)}/environments/${seg(name)}`),
  pipelines: async () => (await call<{ items: Pipeline[] }>('GET', '/api/v1/pipelines')).items.map(withApprovals),
  stageChanges: (ns: string, name: string, stage: string) =>
    call<StageChanges>('GET', `/api/v1/namespaces/${seg(ns)}/pipelines/${seg(name)}/stages/${seg(stage)}/changes`),
  release: (ns: string, name: string, stage: string) =>
    call<ReleasePlan>('GET', `/api/v1/namespaces/${seg(ns)}/pipelines/${seg(name)}/stages/${seg(stage)}/release`),
  approve: (ns: string, name: string, stage: string, proposal: string, commit?: string, tag?: string) =>
    call<void>('POST', `/api/v1/namespaces/${seg(ns)}/pipelines/${seg(name)}/stages/${seg(stage)}/approve`, {
      proposal, commit, tag,
    }),
  promoteNow: (ns: string, name: string, stage: string, proposal: string) =>
    call<void>('POST', `/api/v1/namespaces/${seg(ns)}/pipelines/${seg(name)}/stages/${seg(stage)}/promote`, { proposal }),
  pausePipeline: (ns: string, name: string, paused: boolean) =>
    call<void>('POST', `/api/v1/namespaces/${seg(ns)}/pipelines/${seg(name)}/pause`, { paused }),
  projects: async () => (await call<{ items: Project[] }>('GET', '/api/v1/projects')).items,
  users: async () => (await call<{ items: HubUser[] }>('GET', '/api/v1/users')).items,
  environments: async () => (await call<{ items: Environment[] }>('GET', '/api/v1/environments')).items,
  createUser: (u: UserInput) => call<{ name: string; password?: string }>('POST', '/api/v1/users', u),
  updateUser: (name: string, u: UserInput) => call<{ name: string }>('PUT', `/api/v1/users/${seg(name)}`, u),
  deleteUser: (name: string) => call<void>('DELETE', `/api/v1/users/${seg(name)}`),
  /** Without a password, the hub generates one and returns it once. */
  resetPassword: (name: string, password?: string) =>
    call<{ name: string; password?: string }>('POST', `/api/v1/users/${seg(name)}/password`, password ? { password } : undefined),
  tree: async (ns: string, name: string) =>
    (await call<{ nodes: TreeNode[] }>('GET', `/api/v1/namespaces/${seg(ns)}/applications/${seg(name)}/tree`)).nodes,
  /** The YAML of one object of the application, as it is in the cluster. */
  resource: async (ns: string, name: string, n: TreeNode) => {
    const q = new URLSearchParams({ group: n.group ?? '', version: n.version, kind: n.kind, namespace: n.namespace ?? '', name: n.name })
    return (await call<{ yaml: string }>('GET', `/api/v1/namespaces/${seg(ns)}/applications/${seg(name)}/resource?${q}`)).yaml
  },
  groups: async () => (await call<{ items: Group[] }>('GET', '/api/v1/groups')).items,
  saveGroup: (name: string, body: { members: string[]; access: GroupGrant[] }) => call<{ name: string }>('PUT', `/api/v1/groups/${seg(name)}`, body),
  deleteGroup: (name: string) => call<void>('DELETE', `/api/v1/groups/${seg(name)}`),
  createProject: (ns: string, name: string, spec: Project['spec']) =>
    call<Project>('POST', `/api/v1/namespaces/${seg(ns)}/projects`, { name, spec }),
  updateProject: (ns: string, name: string, spec: Project['spec'], resourceVersion?: string) =>
    call<Project>('PUT', `/api/v1/namespaces/${seg(ns)}/projects/${seg(name)}`, { spec, resourceVersion }),
  deleteProject: (ns: string, name: string) => call<void>('DELETE', `/api/v1/namespaces/${seg(ns)}/projects/${seg(name)}`),
  createCluster: (name: string, displayName: string) => call<{ name: string }>('POST', '/api/v1/clusters', { name, displayName }),
  agentInstall: (cluster: string, hubURL: string) =>
    call<AgentInstall>('GET', `/api/v1/clusters/${seg(cluster)}/agent${hubURL ? `?hubURL=${encodeURIComponent(hubURL)}` : ''}`),
  clusters: async () => (await call<{ items: Cluster[] }>('GET', '/api/v1/clusters')).items,
}
