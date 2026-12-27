// Sample data for designing and demonstrating the UI without a hub: `yarn dev --mode demo`.
// The production build never includes this file (VITE_DEMO is only set in that mode).
import type { AddonStatus, Application, Cluster, Me, Pipeline, Project, TreeNode } from './types'

const ago = (seconds: number) => new Date(Date.now() - seconds * 1000).toISOString()
// The hub shares projects, repositories and clusters from its own namespace; what a project holds lives in its own.
const hub = (name: string) => ({ name, namespace: 'proacd-system' })
const inProject = (project: string, name: string) => ({ name, namespace: `proj-${project}` })
const sha = (s: string) => s.padEnd(40, '0')

function app(
  name: string, project: string, cluster: string, namespace: string, path: string,
  sync: string, health: string, revision: string, syncedAgo: number,
  extra: Partial<NonNullable<Application['status']>> = {},
): Application {
  const kinds = [
    { group: 'apps', version: 'v1', kind: 'Deployment', namespace, name },
    { version: 'v1', kind: 'Service', namespace, name },
    { version: 'v1', kind: 'ConfigMap', namespace, name: `${name}-config` },
    { version: 'v1', kind: 'ServiceAccount', namespace, name },
  ]
  return {
    metadata: inProject(project, name),
    spec: {
      project,
      source: { repository: `${project}-config`, path, targetRevision: 'main' },
      destination: { cluster, namespace },
    },
    status: {
      syncStatus: sync, healthStatus: health, revision: sha(revision), lastSyncedAt: ago(syncedAgo),
      resources: kinds, conditions: [{ type: 'Ready', status: 'True', reason: 'Reconciled' }], ...extra,
    },
  }
}

const applications: Application[] = [
  app('shop-web', 'shop', 'in-cluster', 'shop-dev', 'apps/web/dev', 'Synced', 'Healthy', '4f6b63d', 240),
  app('shop-web-stg', 'shop', 'eu-west', 'shop-stg', 'apps/web/stg', 'Synced', 'Healthy', '4f6b63d', 1260),
  app('shop-web-prod', 'shop', 'eu-west', 'shop-prod', 'apps/web/prod', 'OutOfSync', 'Healthy', 'a91c0e2', 7200, {
    outOfSyncReason: 'Deployment/shop-prod/shop-web-prod: spec.template.spec.containers[0].image: "ghcr.io/acme/web:2.14.1" (Git) != "ghcr.io/acme/web:2.13.4" (cluster)\nConfigMap/shop-prod/shop-web-prod-config: data.FEATURE_FLAGS: "checkout-v2" (Git) != "" (cluster)',
  }),
  app('shop-api', 'shop', 'eu-west', 'shop-prod', 'apps/api/prod', 'Synced', 'Progressing', '7be44d1', 95),
  app('shop-worker', 'shop', 'eu-west', 'shop-prod', 'apps/worker/prod', 'Synced', 'Degraded', '7be44d1', 5400, {
    conditions: [{ type: 'Ready', status: 'True', reason: 'Reconciled' }],
  }),
  app('payments-gateway', 'payments', 'us-east', 'payments', 'gateway', 'Synced', 'Healthy', 'c02d9aa', 3100),
  app('payments-ledger', 'payments', 'us-east', 'payments', 'ledger', 'Synced', 'Healthy', 'c02d9aa', 3100),
  app('search-indexer', 'platform', 'us-east', 'search', 'search/indexer', 'OutOfSync', 'Healthy', '19ac5f0', 86400, {
    outOfSyncReason: 'StatefulSet/search/indexer: spec.replicas: 5 (Git) != 3 (cluster)',
  }),
  app('observability', 'platform', 'in-cluster', 'monitoring', 'observability', 'Synced', 'Healthy', '19ac5f0', 600),
  app('edge-gateway', 'platform', 'edge-sp', 'edge', 'edge/gateway', 'Unknown', 'Unknown', '19ac5f0', 172800, {
    conditions: [{ type: 'Ready', status: 'False', reason: 'ClusterUnavailable', message: 'the agent of cluster "edge-sp" is not connected' }],
  }),
]

// Many applications in one project, to show how a long list behaves.
const manyApps = Array.from({ length: 22 }, (_, i) => {
  const n = String(i + 1).padStart(2, '0')
  const health = i === 17 ? 'Degraded' : i === 20 ? 'Progressing' : 'Healthy'
  const sync = i === 19 ? 'OutOfSync' : 'Synced'
  return app(`mesh-svc-${n}`, 'platform', i % 2 ? 'us-east' : 'eu-west', `mesh-${n}`, `mesh/svc-${n}`, sync, health, '19ac5f0', 600 + i * 90)
})
applications.push(...manyApps)

/** Makes an application one that ProaCD manages: templates from its repository, values from the configuration one. */
const manage = (a: Application, project: string, name: string, environment: string) => {
  const path = `projects/${project}/apps/${name}`
  a.spec.environment = environment
  a.spec.source = {
    repository: 'shop-config', path: 'proacd', targetRevision: 'main', helm: { releaseName: name },
    values: { repository: 'proacd-config', path, files: ['values.yaml', `${environment}/values.yaml`, `${environment}/release.yaml`] },
  }
  a.status = { ...a.status, templatesRevision: '9c1a7e2b5d0f4a86b3c1d9e7f2a4b6c8d0e1f3a5' }
}

// The web of the shop runs in the three environments its pipeline promotes through.
for (const a of applications) {
  if (a.status && a.status.healthStatus !== 'Unknown') a.status.images = [`ghcr.io/acme/${a.metadata.name}:1.${a.metadata.name.length}.0`]
}
for (const [name, tag] of [['shop-web', '2.14.1'], ['shop-web-stg', '2.14.1'], ['shop-web-prod', '2.13.4']]) {
  const found = applications.find((a) => a.metadata.name === name)
  if (found?.status) found.status.images = [`ghcr.io/acme/web:${tag}`]
}
for (const [name, environment] of [['shop-web', 'shop-dev'], ['shop-web-stg', 'shop-stg'], ['shop-web-prod', 'shop-prod']]) {
  manage(applications.find((a) => a.metadata.name === name)!, 'shop', 'web', environment)
}

// Another one, with two environments.
for (const [env, cluster] of [['shop-dev', 'in-cluster'], ['shop-prod', 'eu-west']]) {
  const service = app(`checkout-${env}`, 'shop', cluster, env, 'projects/shop/apps/checkout', 'Synced', 'Healthy', '4f6b63d', 500)
  manage(service, 'shop', 'checkout', env)
  applications.push(service)
}

const release = (project: string, name: string, env: string) => `projects/${project}/apps/${name}/${env}/release.yaml`

const pipelines: Pipeline[] = [
  {
    metadata: inProject('shop', 'checkout'),
    spec: {
      project: 'shop', repository: 'proacd-config', branch: 'main', strategy: 'Commit',
      templates: { repository: 'shop-config', path: 'proacd', branch: 'main' },
      images: [{ name: 'checkout', repository: 'ghcr.io/acme/checkout', policy: { semver: '>=0.0.0' }, write: { key: 'image.tag' } }],
      stages: [
        { name: 'shop-dev', environment: 'shop-dev', path: release('shop', 'checkout', 'shop-dev') },
        { name: 'shop-prod', environment: 'shop-prod', path: release('shop', 'checkout', 'shop-prod'), approval: { required: true } },
      ],
    },
    status: {
      stages: [
        { name: 'shop-dev', phase: 'Healthy', revision: sha('4f6b63d') },
        { name: 'shop-prod', phase: 'WaitingApproval', revision: sha('4f6b63d'), proposal: '5b1f0c9d2a7e', message: '1 file(s) differ from stage "shop-dev" (release.yaml)' },
      ],
    },
  },
  {
    metadata: inProject('shop', 'web'),
    spec: {
      project: 'shop', repository: 'proacd-config', branch: 'main', strategy: 'Commit',
      images: [{ name: 'web', repository: 'ghcr.io/acme/shop-web', policy: { semver: '>=1.0.0' }, write: { key: 'image.tag' } }],
      stages: [
        { name: 'dev', environment: 'shop-dev', path: release('shop', 'web', 'shop-dev') },
        { name: 'stg', environment: 'shop-stg', path: release('shop', 'web', 'shop-stg') },
        { name: 'prod', environment: 'shop-prod', path: release('shop', 'web', 'shop-prod'), approval: { required: true, groups: ['shop-release'] } },
      ],
    },
    status: {
      stages: [
        { name: 'dev', phase: 'Healthy', revision: sha('4f6b63d') },
        { name: 'stg', phase: 'Healthy', revision: sha('4f6b63d') },
        {
          name: 'prod', phase: 'WaitingApproval', revision: sha('a91c0e2'), proposal: '27cb2d14279a',
          message: '1 file(s) differ from stage "stg" (release.yaml). Approve it with: proa pipeline approve web prod',
        },
      ],
    },
  },
  {
    metadata: inProject('payments', 'payments'),
    spec: {
      project: 'payments', repository: 'proacd-config',
      stages: [
        { name: 'dev', environment: 'payments-dev', path: release('payments', 'gateway', 'payments-dev') },
        { name: 'prod', environment: 'payments', path: release('payments', 'gateway', 'payments'), approval: { required: true } },
      ],
    },
    status: {
      stages: [
        { name: 'dev', phase: 'Healthy', revision: sha('c02d9aa') },
        {
          name: 'prod', phase: 'Promoting', revision: sha('9d1e7b3'), branch: 'proacd/payments/prod-8e03c5a1f2b7',
          message: 'https://gitlab.acme.dev/payments/config/-/merge_requests/41 is waiting to be merged into main',
        },
      ],
    },
  },
  {
    metadata: inProject('nginx', 'nginx'),
    spec: {
      project: 'nginx', repository: 'proacd-config',
      stages: [{ name: 'dev', environment: 'nginx-dev', path: release('nginx', 'nginx', 'nginx-dev') }, { name: 'prod', environment: 'nginx-prod', path: release('nginx', 'nginx', 'nginx-prod') }],
    },
    status: {
      stages: [
        { name: 'dev', phase: 'Healthy', revision: sha('42f5c75') },
        { name: 'prod', phase: 'Failed', revision: sha('f203562'), message: 'Promoting from "dev": the source environment changed while promoting' },
      ],
    },
  },
  {
    metadata: inProject('nginx', 'nginx-site'),
    spec: {
      project: 'nginx', repository: 'proacd-config',
      stages: [
        { name: 'dev', environment: 'nginx-dev', path: release('nginx', 'site', 'nginx-dev') },
        { name: 'stg', environment: 'nginx-stg', path: release('nginx', 'site', 'nginx-stg'), approval: { required: true } },
        { name: 'prod', environment: 'nginx-prod', path: release('nginx', 'site', 'nginx-prod'), promoteAfter: '72h0m0s' },
      ],
    },
    status: {
      stages: [
        { name: 'dev', phase: 'Healthy', revision: sha('42f5c75') },
        { name: 'stg', phase: 'Healthy', revision: sha('42f5c75') },
        {
          name: 'prod', phase: 'Scheduled', revision: sha('c02d9aa'), proposal: '5be0a77c91d3',
          promoteAt: new Date(Date.now() + (2 * 24 + 4) * 3600_000).toISOString(),
          message: 'Promotes the change from stage "stg" after 72h0m0s of being healthy there',
        },
      ],
    },
  },
]

const cluster = (name: string, displayName: string, connected: boolean, k8s: string, beat: number): Cluster => ({
  metadata: hub(name),
  spec: { displayName },
  status: { connected, kubernetesVersion: k8s, agentVersion: '0.1.0', lastHeartbeat: ago(beat) },
})

const clusters: Cluster[] = [
  cluster('in-cluster', 'Hub cluster', true, 'v1.33.2', 4),
  cluster('eu-west', 'Europe West', true, 'v1.32.5', 7),
  cluster('us-east', 'US East', true, 'v1.33.1', 3),
  cluster('edge-sp', 'Edge São Paulo', false, 'v1.31.9', 9000),
]

// The first application has a history to roll back through, and automatic sync on, to show what that asks.
applications[0].spec.syncPolicy = { automated: { selfHeal: true } }
applications[0].status = {
  ...applications[0].status,
  history: [
    { id: 1, revision: sha('c02d9aa'), syncedAt: ago(9000), trigger: 'Automated' },
    { id: 2, revision: sha('a91c0e2'), syncedAt: ago(3600), trigger: 'Manual', by: 'rita@acme.dev' },
    { id: 3, revision: sha('4f6b63d'), syncedAt: ago(240), trigger: 'Automated' },
  ],
}

// What the hub finds out by asking each cluster about External Secrets.
const secretsOf: Record<string, AddonStatus> = {
  'in-cluster': { state: 'Installed', version: 'v0.20.4', managedBy: 'ProaCD' },
  'eu-west': { state: 'Installed', version: 'v0.19.2', managedBy: 'Others' },
  'us-east': { state: 'NotInstalled' },
}
for (const c of clusters) c.addons = { externalSecrets: secretsOf[c.metadata.name] ?? { state: 'Unknown' } }

const me: Me = {
  identity: { subject: 'rita', email: 'rita@acme.dev', name: 'Rita Alves', groups: ['shop-release', 'everyone'] },
  admin: true,
  hubNamespace: 'proacd-system',
  projectNamespacePrefix: 'proj-',
  projects: [{ namespace: 'proacd-system', name: 'shop', permissions: ['view', 'approve'] }],
}

const proj = (name: string, description: string, icon: string, color: string, destinations: [string, string][], roles: Project['spec']['roles']): Project => ({
  metadata: hub(name),
  spec: {
    description,
    sourceRepositories: [`${name}-config`],
    destinations: destinations.map(([cluster, namespace]) => ({ cluster, namespace })),
    display: { icon, color },
    roles,
  },
})

const projects: Project[] = [
  proj('shop', 'Storefront, API and background workers', '🛍️', '#f26b3a', [['in-cluster', 'shop-dev'], ['eu-west', 'shop-*']], [
    { name: 'developer', groups: ['shop-devs'], permissions: ['sync'], environments: ['shop-dev', 'shop-stg'] },
    { name: 'release-manager', groups: ['shop-release'], permissions: ['approve', 'promote'], environments: ['shop-prod'] },
    { name: 'viewer', groups: ['everyone'], permissions: ['view'] },
  ]),
  proj('payments', 'Card payments and the ledger', '💳', '#13a06f', [['us-east', 'payments']], [
    { name: 'owner', groups: ['payments-team'], permissions: ['admin'] },
    { name: 'viewer', groups: ['everyone'], permissions: ['view'] },
  ]),
  proj('platform', 'Shared services for every team', '🧱', '#6b5bd6', [['*', '*']], [
    { name: 'platform-admin', groups: ['platform-admins'], permissions: ['admin'] },
  ]),
  proj('nginx', 'The nginx example', '🌐', '#2f6fed', [['in-cluster', 'nginx-*']], [
    { name: 'developer', groups: ['nginx-devs'], permissions: ['sync'], environments: ['nginx-dev'] },
    { name: 'release-manager', groups: ['nginx-release'], permissions: ['approve'], environments: ['nginx-prod'] },
  ]),
]

/** Answers an API call from the sample data. */
/** The live tree of a demo application: its resources, and under the Deployment a ReplicaSet and Pods. */
function demoTree(name: string): { nodes: TreeNode[] } {
  const a = applications.find((x) => x.metadata.name === name)
  const health = a?.status?.healthStatus ?? 'Healthy'
  const ago = (min: number) => new Date(Date.now() - min * 60_000).toISOString()
  const pod = (suffix: string, bad: boolean): TreeNode => ({
    version: 'v1', kind: 'Pod', namespace: a?.spec.destination.namespace, name: `${name}-7d9c6b-${suffix}`,
    health: bad ? 'Degraded' : health === 'Progressing' ? 'Progressing' : 'Healthy',
    info: bad ? 'CrashLoopBackOff, 0/1 ready, 7 restarts' : 'Running, 1/1 ready', createdAt: ago(bad ? 95 : 40),
  })
  const bad = health === 'Degraded'
  const nodes = (a?.status?.resources ?? []).map<TreeNode>((r) => ({
    group: r.group, version: r.version, kind: r.kind, namespace: r.namespace, name: r.name,
    health: r.kind === 'Deployment' ? health : 'Healthy', createdAt: ago(300),
    info: r.kind === 'Deployment' ? (bad ? '2/3 ready' : '3/3 ready') : undefined,
    children: r.kind === 'Deployment'
      ? [{ group: 'apps', version: 'v1', kind: 'ReplicaSet', namespace: r.namespace, name: `${name}-7d9c6b`, health: bad ? 'Progressing' : health, info: bad ? '2/3 ready' : '3/3 ready', createdAt: ago(95), children: [pod('x4k2p', false), pod('m8q1z', false), pod('c5v7d', bad)] }]
      : undefined,
  }))
  return { nodes }
}

export async function demoCall(method: string, path: string): Promise<unknown> {
  await new Promise((r) => setTimeout(r, 120))
  if (method === 'POST' && /\/addons\/external-secrets$/.test(path)) return { application: 'external-secrets-demo' }
  if (method === 'POST' && path === '/api/v1/clusters') return { name: 'new-cluster' }
  if (method === 'GET' && /^\/api\/v1\/clusters\/[^/]+\/agent/.test(path)) {
    const hubURL = new URLSearchParams(path.split('?')[1] ?? '').get('hubURL') ?? 'https://agents.acme.dev'
    return { ready: true, hubURL, token: 'demo-token', helm: 'helm upgrade --install proacd-agent oci://ghcr.io/proacd/charts/proacd-agent \\\n  --namespace proacd-agent --create-namespace -f - <<\'EOF\'\nhubURL: "https://agents.acme.dev/connect"\ntoken: "demo"\nEOF', manifest: `apiVersion: v1\nkind: Namespace\nmetadata:\n  name: proacd-agent\n---\n# ...\n  args:\n    - --hub-url=${hubURL}/connect\n---\nstringData:\n  token: "demo-token"\n` }
  }
  if (method === 'POST' && path === '/api/v1/users') return { name: 'new-user', password: 'demo-Password-1234' }
  if (method === 'POST' && path.endsWith('/password')) return { password: 'demo-Password-1234' }
  if (method === 'POST' && /^\/api\/v1\/namespaces\/[^/]+\/applications$/.test(path)) {
    // The demo keeps nothing: the application it "creates" is the first one, so the page it opens works.
    return applications[0]
  }
  if (method === 'POST' && /\/repositories\/[^/]+\/webhook$/.test(path)) return { path: '/api/v1/webhooks/proacd-system/shop-config', secret: 'demo-0f3c9a7e51b24d8c9e6a1f40b7d2c385' }
  if ((method === 'POST' || method === 'PUT') && /\/repositories(\/[^/]+)?$/.test(path)) {
    return { namespace: 'proacd-system', name: 'new-repository', url: 'https://example.com/new.git', hasCredentials: false, applications: 0 }
  }
  const hook = /^\/api\/v1\/namespaces\/([^/]+)\/pipelines\/([^/]+)\/deploy-webhook$/.exec(path)
  if (hook) {
    const view = { enabled: method === 'POST', path: `/api/v1/deploy/${hook[1]}/${hook[2]}`, environment: 'shop-dev' }
    return method === 'POST' ? { ...view, token: 'proa_demo0f3c9a7e51b24d8c9e6a1f40b7d2c385' } : view
  }
  if (method === 'POST' && /\/applications\/[^/]+\/environments$/.test(path)) return { application: 'new-application' }
  if ((method === 'POST' || method === 'PUT') && /\/environments(\/[^/]+)?$/.test(path)) {
    return { metadata: inProject('shop', 'new-environment'), spec: { project: 'shop', cluster: 'eu-west' } }
  }
  if ((method === 'POST' || method === 'PUT') && /\/pipelines(\/[^/]+)?$/.test(path)) return pipelines[0]
  const held = /\/applications\/([^/]+)\/pause$/.exec(path)
  if (method === 'POST' && held) {
    const at = applications.findIndex((a) => a.metadata.name === held[1])
    if (at >= 0) applications[at] = { ...applications[at], spec: { ...applications[at].spec, paused: !applications[at].spec.paused } }
    return undefined
  }
  const synced = /\/applications\/([^/]+)\/sync$/.exec(path)
  if (method === 'POST' && synced) {
    const i = applications.findIndex((a) => a.metadata.name === decodeURIComponent(synced[1]))
    // A new object, as a server would send: the screens compare what they get with what they had.
    setTimeout(() => {
      if (i >= 0) applications[i] = { ...applications[i], status: { ...applications[i].status, lastSyncedAt: new Date().toISOString() } }
    }, 3_000)
    return undefined
  }
  if (/\/pipelines\/[^/]+\/stages\/[^/]+\/changes$/.test(path)) {
    const stage = path.split('/').at(-2)!
    const proposal = pipelines.flatMap((p) => p.status?.stages ?? []).find((s) => s.name === stage && s.proposal)?.proposal ?? ''
    return {
      from: 'stg', to: stage, proposal,
      current: { image: '2.13.4', templates: '9c1a7e2b5d0f4a86b3c1d9e7f2a4b6c8d0e1f3a5' },
      next: { image: '2.14.1', templates: '4f6b63d91a2c4e8f7b0d3a5c6e9f1b2d4a8c0e7f' },
      files: [
        { path: 'release.yaml', before: 'image:\n  tag: 2.13.4\ntemplates:\n  revision: 9c1a7e2\n', after: 'image:\n  tag: 2.14.1\ntemplates:\n  revision: 4f6b63d\n' },
        { path: 'deployment.yaml', before: 'containers:\n  - name: web\n    resources: {}\n', after: 'containers:\n  - name: web\n    resources:\n      limits:\n        memory: 256Mi\n' },
      ],
    }
  }
  const valuesOf = /\/applications\/([^/]+)\/values$/.exec(path)
  if (method === 'GET' && valuesOf) {
    return {
      common: 'image:\n  repository: ghcr.io/acme/checkout\nport: 8080\nenv:\n  LOG_LEVEL: info\n', environment: 'replicas: 3\nhost: checkout.acme.dev\n',
      release: 'image:\n  tag: 2.14.1\ntemplates:\n  revision: 9c1a7e2b5d0f4a86b3c1d9e7f2a4b6c8d0e1f3a5\n', revision: 'demo',
    }
  }
  if (path === '/api/v1/config-repository' && method === 'GET') {
    return { connected: true, name: 'proacd-config', branch: 'main', url: 'https://git.acme.dev/platform/proacd-config.git' }
  }
  if (method !== 'GET') return undefined
  if (path === '/api/v1/repositories') {
    return {
      items: [
        { namespace: 'proacd-system', name: 'shop-config', url: 'https://git.acme.dev/shop/config.git', provider: 'gitlab', hasCredentials: true, managedCredentials: true, webhook: true, ready: 'True', lastCheck: new Date(Date.now() - 120_000).toISOString(), applications: 12 },
        { namespace: 'proacd-system', name: 'proacd-config', url: 'https://git.acme.dev/platform/proacd-config.git', provider: 'gitlab', hasCredentials: true, managedCredentials: true, ready: 'True', lastCheck: new Date(Date.now() - 30_000).toISOString(), applications: 2 },
        { namespace: 'proacd-system', name: 'payments-config', url: 'git@git.acme.dev:payments/config.git', hasCredentials: true, secret: 'payments-deploy-key', ready: 'True', lastCheck: new Date(Date.now() - 300_000).toISOString(), applications: 2 },
        { namespace: 'proacd-system', name: 'legacy-charts', url: 'https://charts.acme.dev/legacy.git', hasCredentials: false, ready: 'False', message: 'authentication required', lastCheck: new Date(Date.now() - 60_000).toISOString(), applications: 0 },
      ],
    }
  }
  if (path === '/api/v1/me') return me
  const res = /^\/api\/v1\/namespaces\/[^/]+\/applications\/[^/]+\/resource\?(.*)$/.exec(path)
  if (res) {
    const q = new URLSearchParams(res[1])
    const kind = q.get('kind') ?? ''
    const ns = q.get('namespace') ?? ''
    const api = q.get('group') ? `${q.get('group')}/${q.get('version')}` : (q.get('version') ?? 'v1')
    const data = kind === 'Secret' ? 'data:\n  password: <hidden by ProaCD>\n' : ''
    return { yaml: `apiVersion: ${api}\nkind: ${kind}\nmetadata:\n  name: ${q.get('name')}\n${ns ? `  namespace: ${ns}\n` : ''}${data}` }
  }
  const tree = /^\/api\/v1\/namespaces\/[^/]+\/applications\/([^/]+)\/tree$/.exec(path)
  if (tree) return demoTree(tree[1])
  if (path === '/api/v1/applications') return { items: applications }
  if (path === '/api/v1/pipelines') return { items: pipelines }
  if (path === '/api/v1/ssh-keys') return { items: [{ name: 'gitlab', publicKey: 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIDemoOnlyNotARealKey000000000000000000000', repositories: ['shop-config'] }] }
  if (path === '/api/v1/registries') return { items: [{ name: 'ghcr', host: 'ghcr.io', projects: ['shop'] }] }
  if (path === '/api/v1/notification-channels') return { items: [
    { name: 'team-slack', type: 'slack', language: 'en', projects: ['shop'], clusterAlerts: true, lastSentAt: new Date(Date.now() - 600_000).toISOString() },
  ] }
  if (path === '/api/v1/clusters') return { items: clusters }
  if (path === '/api/v1/projects') return { items: projects }
  if (path === '/api/v1/groups') {
    return {
      items: [
        { name: 'proacd-admins', members: ['admin'], access: [], admin: true },
        { name: 'shop-devs', members: ['dana', 'rita'], access: [{ namespace: 'proacd-system', project: 'shop', role: 'developer', permissions: ['sync'], environments: ['shop-dev', 'shop-stg'], shared: false }], admin: false },
        { name: 'shop-release', members: ['rita'], access: [{ namespace: 'proacd-system', project: 'shop', role: 'release-manager', permissions: ['approve', 'promote'], environments: ['shop-prod'], shared: false }], admin: false },
      ],
    }
  }
  if (path === '/api/v1/environments') {
    return { items: ['dev', 'stg', 'prod'].map((n) => ({ metadata: inProject('shop', `shop-${n}`), spec: { project: 'shop', cluster: n === 'prod' ? 'us-east' : 'eu-west', namespace: `shop-${n}` } })) }
  }
  if (path === '/api/v1/users') {
    return {
      items: [
        { name: 'admin', displayName: 'Administrator', groups: ['proacd-admins'], disabled: false, ready: true, passwordSecret: 'admin-password' },
        { name: 'dana', displayName: 'Dana Developer', email: 'dana@acme.dev', groups: ['shop-devs'], disabled: false, ready: true, passwordSecret: 'dana-password' },
        { name: 'rita', displayName: 'Rita Release', email: 'rita@acme.dev', groups: ['shop-release'], disabled: true, ready: false, passwordSecret: 'rita-password' },
      ],
    }
  }
  const m = /\/namespaces\/([^/]+)\/applications\/([^/]+)$/.exec(path)
  if (m) {
    const found = applications.find((a) => a.metadata.name === decodeURIComponent(m[2]))
    if (found) return found
  }
  throw Object.assign(new Error('not found'), { status: 404 })
}
