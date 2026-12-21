import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import i18n from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { resources } from '../i18n'
import type { TreeNode } from '../types'
import { ResourceTree } from './ResourceTree'

const nodes: TreeNode[] = [
  {
    group: 'apps', version: 'v1', kind: 'Deployment', namespace: 'shop', name: 'web', health: 'Progressing', info: '1/2 ready',
    children: [{
      group: 'apps', version: 'v1', kind: 'ReplicaSet', namespace: 'shop', name: 'web-abc', health: 'Progressing', info: '1/2 ready',
      children: [
        { version: 'v1', kind: 'Pod', namespace: 'shop', name: 'web-abc-1', health: 'Healthy', info: 'Running, 1/1 ready' },
        { version: 'v1', kind: 'Pod', namespace: 'shop', name: 'web-abc-2', health: 'Degraded', info: 'CrashLoopBackOff, 0/1 ready, 5 restarts' },
      ],
    }],
  },
  { version: 'v1', kind: 'Service', namespace: 'shop', name: 'web', health: 'Healthy' },
]
// A plain function, not a spy: a spy keeps the promises it returns, and a rejected one fails the test.
let answer: () => Promise<TreeNode[]> = () => Promise.resolve([])
vi.mock('./YamlView', () => ({ default: ({ text }: { text: string }) => <pre>{text}</pre> }))
vi.mock('../api', () => ({ api: { tree: () => answer(), resource: (_ns: string, _name: string, n: TreeNode) => Promise.resolve(`kind: ${n.kind}\nmetadata:\n  name: ${n.name}\n`) } }))

async function setup() {
  const instance = i18n.createInstance()
  await instance.init({ resources, lng: 'en', fallbackLng: 'en', interpolation: { escapeValue: false } })
  render(
    <I18nextProvider i18n={instance}>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <ResourceTree namespace="default" name="web" fallback={<p>plain list</p>} />
      </QueryClientProvider>
    </I18nextProvider>,
  )
}

describe('ResourceTree', () => {
  beforeEach(() => { answer = () => Promise.resolve([]) })

  it('shows the objects with what they own, and collapses a branch', async () => {
    answer = () => Promise.resolve(nodes)
    await setup()
    const list = await screen.findByRole('tree')
    expect(within(list).getAllByRole('treeitem').map((r) => r.getAttribute('aria-level'))).toEqual(['1', '2', '3', '3', '1'])
    expect(within(list).getByText('CrashLoopBackOff, 0/1 ready, 5 restarts')).toBeInTheDocument()

    await userEvent.click(screen.getByRole('button', { name: 'Collapse: web-abc' }))
    expect(within(list).queryByText('web-abc-1')).toBeNull()
    await userEvent.click(screen.getByRole('button', { name: 'Expand all' }))
    expect(within(list).getByText('web-abc-1')).toBeInTheDocument()
  })

  it('can show only the branches that need attention', async () => {
    answer = () => Promise.resolve(nodes)
    await setup()
    await screen.findByRole('tree')
    await userEvent.click(screen.getByLabelText(/Only what needs attention/))
    const list = screen.getByRole('tree')
    expect(within(list).getByText('web-abc-2')).toBeInTheDocument()
    expect(within(list).queryByText('web-abc-1')).toBeNull()
    expect(within(list).queryByText('Service')).toBeNull()
  })

  it('opens the YAML of an object, and not of one that is missing', async () => {
    answer = () => Promise.resolve([...nodes, { version: 'v1', kind: 'ConfigMap', namespace: 'shop', name: 'gone', health: 'Missing' }])
    await setup()
    await screen.findByRole('tree')
    expect(screen.queryByRole('button', { name: /View the YAML of ConfigMap gone/ })).toBeNull()
    await userEvent.click(screen.getByRole('button', { name: 'View the YAML of Service web' }))
    const drawer = await screen.findByRole('complementary', { name: 'YAML of Service web' })
    expect(await within(drawer).findByText(/name: web/)).toBeInTheDocument()
    // The tree stays usable: another YAML button swaps what the drawer shows.
    await userEvent.click(screen.getByRole('button', { name: 'View the YAML of Pod web-abc-1' }))
    expect(await screen.findByRole('complementary', { name: 'YAML of Pod web-abc-1' })).toBeInTheDocument()
    expect(screen.queryByRole('complementary', { name: 'YAML of Service web' })).toBeNull()
    await userEvent.keyboard('{Escape}')
    expect(screen.queryByRole('complementary')).toBeNull()
  })

  it('falls back to the plain list when the cluster cannot be read', async () => {
    answer = () => Promise.reject(new Error('the cluster is not reachable: agent not connected'))
    await setup()
    expect(await screen.findByText('plain list')).toBeInTheDocument()
    expect(screen.getByText(/agent not connected/)).toBeInTheDocument()
  })
})
