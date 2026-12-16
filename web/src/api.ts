import { idToken } from './auth'
import type { Project, Application, Cluster, Me, Pipeline } from './types'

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
  pipelines: async () => (await call<{ items: Pipeline[] }>('GET', '/api/v1/pipelines')).items,
  approve: (ns: string, name: string, stage: string, proposal: string) =>
    call<void>('POST', `/api/v1/namespaces/${seg(ns)}/pipelines/${seg(name)}/stages/${seg(stage)}/approve`, {
      proposal,
    }),
  projects: async () => (await call<{ items: Project[] }>('GET', '/api/v1/projects')).items,
  clusters: async () => (await call<{ items: Cluster[] }>('GET', '/api/v1/clusters')).items,
}
