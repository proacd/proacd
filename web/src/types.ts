// The parts of the API objects that the UI reads.

export interface Meta {
  name: string
  namespace: string
  resourceVersion?: string
  annotations?: Record<string, string>
}

export interface Condition {
  type: string
  status: string
  reason?: string
  message?: string
}

export interface ResourceRef {
  group?: string
  version: string
  kind: string
  namespace?: string
  name: string
}

export interface Application {
  metadata: Meta
  spec: {
    project: string
    source: { repository?: string; builtin?: string; path?: string; targetRevision?: string; type?: 'Directory' | 'Helm' | 'Kustomize'; helm?: { releaseName?: string; valueFiles?: string[] }; /** Set on an application managed by ProaCD: where its values are. */ values?: { repository: string; path: string; targetRevision?: string; files: string[] } }
    /** The environment the application is deployed to; the destination is then the one of the environment. */
    environment?: string
    destination: { cluster: string; namespace?: string }
    deletionPolicy?: 'Orphan' | 'Delete'
    /** Automatic sync is stopped; a person may still sync. */
    paused?: boolean
    syncPolicy?: { automated?: { prune?: boolean; selfHeal?: boolean }; createNamespace?: boolean }
  }
  status?: {
    syncStatus?: string
    healthStatus?: string
    revision?: string
    /** The revision at the tip of the source: newer than revision while a change waits to be synced. */
    sourceRevision?: string
    /** For a managed application, the commit of the templates that run. */
    templatesRevision?: string
    /** The images of the containers that are running in the cluster. */
    images?: string[]
    /** The last syncs, oldest first: a rollback goes back to one of them. */
    history?: SyncRecord[]
    lastSyncedAt?: string
    outOfSyncReason?: string
    resources?: ResourceRef[]
    conditions?: Condition[]
  }
}

/** What approving a stage of a pipeline would change. */
export interface StageChanges {
  from: string
  to: string
  proposal: string
  current: { image?: string; templates?: string }
  next: { image?: string; templates?: string }
  files: { path: string; before: string; after: string }[]
  warning?: string
}

/** One sync of an application. */
export interface SyncRecord {
  id: number
  revision: string
  syncedAt: string
  trigger: 'Automated' | 'Manual' | 'Rollback'
  by?: string
}

/** A Repository, as the hub shows it: the credentials themselves are never sent. */
/** A private SSH key saved in the hub, seen only by its public half. */
export interface SSHKey {
  name: string
  publicKey?: string
  knownHosts?: boolean
  repositories: string[]
}

export interface SSHKeyInput {
  name?: string
  privateKey?: string
  passphrase?: string
  knownHosts?: string
}

export interface RepositoryRef {
  namespace: string
  name: string
  url: string
  type?: string
  provider?: string
  apiURL?: string
  insecureSkipTLSVerify?: boolean
  hasCredentials: boolean
  /** The Git host can tell the hub about pushes: only administrators are told. */
  webhook?: boolean
  /** The hub keeps the Secret, from the credentials typed in the form. */
  managedCredentials?: boolean
  /** The saved key the repository uses. */
  sshKey?: string
  /** The Secret its owner keeps: shown to administrators of the hub only. */
  secret?: string
  /** "True" when reachable, "False" when not, empty when not checked yet. */
  ready?: string
  message?: string
  lastCheck?: string
  applications: number
  resourceVersion?: string
}

/** What the hub gives when it makes a webhook: the secret is shown only this once. */
export interface WebhookInfo {
  path: string
  secret: string
}

export interface RepositoryInput {
  name?: string
  spec: { url: string; type?: string; provider?: string; apiURL?: string; insecureSkipTLSVerify?: boolean; secret?: string; sshKey?: string }
  credentials?: { username?: string; password?: string; token?: string; sshPrivateKey?: string; passphrase?: string; knownHosts?: string }
  removeCredentials?: boolean
  resourceVersion?: string
}

export interface DeployWebhook {
  enabled: boolean
  /** Where the CI sends the new version, on the address of the hub. */
  path: string
  /** The environment that receives it. */
  environment: string
  /** Only right after it is made. */
  token?: string
  last?: { tag: string; commit?: string; at: string }
}

export interface StageTag {
  /** The Repository, of the hub, with the code of the image. */
  repository: string
  /** The image, without a tag, whose tag names the Git tag. */
  image: string
}

export interface ReleasePlan {
  repository: string
  tag: string
  /** Absent when the image does not say which commit built it. */
  commit?: string
  /** The image tag, when it looks like the commit that built it. */
  suggestedCommit?: string
  /** The highest version the repository already has a tag of. */
  latest?: string
}

export interface Stage {
  name: string
  environment: string
  /** The release.yaml of the application in this environment, in the configuration repository. */
  path?: string
  approval?: { required?: boolean; groups?: string[] }
  /** The Git tag created when the change into this stage is approved. */
  createTag?: StageTag
  /** How long what is promoted must have been healthy in the previous stage, as a Go duration: "72h0m0s". */
  promoteAfter?: string
  requireHealthy?: boolean
}

export interface StageStatus {
  name: string
  revision?: string
  phase?: string
  message?: string
  proposal?: string
  branch?: string
  /** When the change pending for this stage is promoted into it, when the stage has a wait. */
  promoteAt?: string
}

export interface Pipeline {
  metadata: Meta
  spec: {
    project: string
    repository?: string
    branch?: string
    strategy?: 'Commit' | 'PullRequest'
    /** The Secret that holds the token of the Git host to open pull requests; the token itself is never sent. */
    pullRequest?: { secretRef?: { name: string } }
    /** Frozen: nothing is promoted while it is true. */
    paused?: boolean
    /** Images watched in their registries, to start the pipeline by itself. */
    images?: ImageUpdate[]
    imageCheckInterval?: string
    /** The templates of a managed application, followed to the first stage. */
    templates?: { repository: string; path: string; branch?: string }
    stages: Stage[]
  }
  status?: { stages?: StageStatus[]; images?: ImageStatus[] }
}

export interface ImageUpdate {
  name: string
  repository: string
  secretRef?: { name: string }
  plainHTTP?: boolean
  policy: { semver?: string; pattern?: string }
  write: { key: string; value?: 'Tag' | 'Image' | 'Digest' }
}

export interface ImageStatus {
  name: string
  latest?: string
  written?: string
  checkedAt?: string
  message?: string
}

export interface PipelineInput {
  name?: string
  spec: Pipeline['spec']
  resourceVersion?: string
  /** An access token of the Git host to open pull requests: only written, never read back. */
  pullRequestToken?: string
  removePullRequestToken?: boolean
  /** Typed for private registries, by image name: only written, never read back. */
  imageCredentials?: Record<string, { username: string; password: string }>
  removeImageCredentials?: string[]
}

export interface EnvironmentInput {
  name?: string
  spec: Environment['spec']
  resourceVersion?: string
}

export interface Cluster {
  metadata: Meta
  spec: { displayName?: string }
  status?: {
    connected?: boolean
    lastHeartbeat?: string
    agentVersion?: string
    kubernetesVersion?: string
  }
  /** What the hub found out by asking the cluster. */
  addons?: { externalSecrets: AddonStatus }
}

export interface AddonStatus {
  state: 'Installed' | 'NotInstalled' | 'Unknown'
  version?: string
  managedBy?: 'ProaCD' | 'Others'
}

export interface Me {
  identity: { subject: string; email?: string; name?: string; groups?: string[] }
  admin: boolean
  projects: { namespace: string; name: string; permissions: string[] }[]
  /** Where the hub lives: new projects and repositories are created there. */
  hubNamespace?: string
  /** Starts the name of the namespace of every project: what a project holds lives in `<prefix><project>`. */
  projectNamespacePrefix?: string
}

export interface ProjectDisplay {
  icon?: string
  iconURL?: string
  color?: string
}

export interface ProjectRole {
  name: string
  groups?: string[]
  permissions?: string[]
  environments?: string[]
}

export interface Project {
  metadata: Meta
  spec: {
    notifications?: ProjectNotification[]
    description?: string
    sourceRepositories?: string[]
    /** Image repositories that pipelines may watch; a trailing * matches anything. None when empty. */
    allowedImages?: string[]
    clusterResources?: string[]
    destinations?: { cluster: string; namespace?: string }[]
    display?: ProjectDisplay
    roles?: ProjectRole[]
  }
}

/** A User of the hub, who signs in with a password. The password itself is never sent. */
export interface HubUser {
  name: string
  displayName?: string
  email?: string
  groups: string[]
  disabled: boolean
  ready: boolean
  message?: string
  passwordSecret?: string
  /** The password is in a Secret the owner manages, so it cannot be changed here. */
  ownSecret: boolean
}

export interface Environment {
  metadata: Meta
  spec: { project: string; cluster?: string; namespace?: string }
}

/** What the UI sends to create or change a user. The name cannot change. */
export interface UserInput {
  name?: string
  displayName: string
  email: string
  groups: string[]
  disabled: boolean
  password?: string
}

export interface GroupAccess {
  namespace: string
  project: string
  role: string
  permissions: string[]
  environments: string[]
  /** The role names other groups too, so it is changed in the project, not here. */
  shared: boolean
}

export interface Group {
  name: string
  members: string[]
  access: GroupAccess[]
  /** Gives administrator access to the hub. */
  admin: boolean
}

export interface GroupGrant {
  namespace: string
  project: string
  permissions: string[]
  environments: string[]
}

/** One object of what an application runs in its cluster, with what it owns under it. */
export interface TreeNode {
  group?: string
  version: string
  kind: string
  namespace?: string
  name: string
  health: string
  info?: string
  createdAt?: string
  children?: TreeNode[]
}

/** The repository ProaCD writes configuration to. The address is told to administrators only. */
export interface ConfigRepository {
  connected: boolean
  name?: string
  url?: string
  branch?: string
}

export interface ConfigRepositoryInput {
  url: string
  branch?: string
  credentials?: RepositoryInput['credentials']
  sshKey?: string
}

/** A web service created from the chart of ProaCD. */
export interface ServiceInput {
  name: string
  project: string
  /** Where the templates of the application are. */
  source: { repository: string; path?: string; branch?: string }
  image: string
  tag: string
  /** Common to every environment, as YAML. */
  values: string
  /** In the order a version goes through them. */
  environments: { environment: string; values: string }[]
  automated: boolean
  /** Takes new images and commits of the templates to the first environment. */
  follow: boolean
  policy?: { semver?: string; pattern?: string }
}

/** The files of a managed application that can be edited. */
export interface ServiceValues {
  common: string
  environment: string
  release: string
  revision: string
}

/** What installs the agent of a cluster. */
export interface Registry {
  name: string
  host: string
  projects: string[]
}

export interface RegistryInput {
  name?: string
  host: string
  projects: string[]
  username?: string
  password?: string
}

export type ChannelType = 'slack' | 'telegram' | 'email'
export type NotificationEvent = 'approval' | 'failure' | 'deployed'

export interface Channel {
  name: string
  type: ChannelType
  language: string
  projects: string[]
  clusterAlerts: boolean
  chatID?: string
  from?: string
  to?: string[]
  lastSentAt?: string
  lastError?: string
}

export type ChannelInput = Omit<Channel, 'name' | 'lastSentAt' | 'lastError'> & { name?: string; token?: string }

export interface ProjectNotification {
  channel: string
  events: NotificationEvent[]
}

export interface AgentInstall {
  ready: boolean
  /** The address of the hub in the manifest; empty while nobody has said it. */
  hubURL: string
  helm?: string
  manifest?: string
  token?: string
}
