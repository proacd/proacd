import { EditorView } from '@codemirror/view'
import { act, fireEvent, render, screen } from '@testing-library/react'
import { useState } from 'react'
import { describe, expect, it } from 'vitest'
import '../i18n'
import { ValuesField } from './ValuesField'

let current = ''
function Harness({ initial }: { initial: string }) {
  const [value, setValue] = useState(initial)
  current = value
  return <ValuesField label="Values" value={value} onChange={setValue} />
}

const editor = async () => EditorView.findFromDOM((await screen.findByRole('textbox', { name: 'Values' })).closest('.cm-editor') as HTMLElement)!

describe('ValuesField', () => {
  it('changes, adds and removes parameters of the same text the editor shows', async () => {
    render(<Harness initial={'# keep me\nreplicas: 1\ndebug: false\n'} />)
    fireEvent.change(screen.getByLabelText('replicas'), { target: { value: '3' } })
    fireEvent.change(screen.getByLabelText('debug'), { target: { value: 'true' } })
    expect(current).toBe('# keep me\nreplicas: 3\ndebug: true\n')

    fireEvent.change(screen.getByLabelText('New parameter in Values'), { target: { value: 'env.LOG_LEVEL' } })
    fireEvent.change(screen.getByLabelText('Value of the new parameter in Values'), { target: { value: 'info' } })
    fireEvent.click(screen.getByRole('button', { name: 'Add' }))
    fireEvent.click(screen.getByRole('button', { name: 'Remove: debug' }))
    expect(current).toBe('# keep me\nreplicas: 3\nenv:\n  LOG_LEVEL: info\n')

    fireEvent.click(screen.getByRole('button', { name: 'YAML' }))
    const view = await editor()
    expect(view.state.doc.toString()).toBe(current)
    act(() => view.dispatch({ changes: { from: 0, to: view.state.doc.length, insert: 'port: 80\n' } }))
    fireEvent.click(screen.getByRole('button', { name: 'Parameters' }))
    expect(screen.getByLabelText('port')).toHaveValue('80')
  })

  it('keeps to the editor while the text is not valid', async () => {
    render(<Harness initial={'a: ['} />)
    expect(screen.getByRole('button', { name: 'Parameters' })).toBeDisabled()
    expect(screen.getByRole('alert')).toHaveTextContent('Invalid YAML')
    expect((await editor()).state.doc.toString()).toBe('a: [')
  })
})
