// The parts of the API objects that the UI reads.

export interface Meta {
  name: string
  namespace: string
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
    destinations?: { cluster: string; namespace?: string }[]
    display?: ProjectDisplay
    roles?: ProjectRole[]
  }
}
