// The parts of the API objects that the UI reads.

export interface Meta {
  name: string
  namespace: string
  resourceVersion?: string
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
    source: { repository: string; path?: string; targetRevision?: string; type?: string }
    destination: { cluster: string; namespace?: string }
  }
  status?: {
    syncStatus?: string
    healthStatus?: string
    revision?: string
    lastSyncedAt?: string
    outOfSyncReason?: string
    resources?: ResourceRef[]
    conditions?: Condition[]
  }
}

export interface Stage {
  name: string
  environment: string
  approval?: { required?: boolean; groups?: string[] }
}

export interface StageStatus {
  name: string
  revision?: string
  phase?: string
  message?: string
  proposal?: string
  branch?: string
}

export interface Pipeline {
  metadata: Meta
  spec: { project: string; stages: Stage[] }
  status?: { stages?: StageStatus[] }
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
}

export interface Me {
  identity: { subject: string; email?: string; name?: string; groups?: string[] }
  admin: boolean
  projects: { namespace: string; name: string; permissions: string[] }[]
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
    description?: string
    sourceRepositories?: string[]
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
  spec: { project: string; cluster?: string; namespace?: string; path?: string }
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
