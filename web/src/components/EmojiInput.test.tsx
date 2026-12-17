import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { describe, expect, it } from 'vitest'
import '../i18n'
import { EmojiInput } from './EmojiInput'

function Harness({ start = '' }: { start?: string }) {
  const [v, setV] = useState(start)
  return <EmojiInput value={v} onChange={setV} label="Icon" />
}

describe('EmojiInput', () => {
  it('still takes an emoji typed or pasted', async () => {
    render(<Harness />)
    await userEvent.type(screen.getByLabelText('Icon'), '🚀')
    expect(screen.getByLabelText('Icon')).toHaveValue('🚀')
  })

  it('opens the picker from the button, and closes it with Escape', async () => {
    render(<Harness />)
    await userEvent.click(screen.getByRole('button', { name: 'Choose an emoji' }))
    expect(screen.getByRole('dialog', { name: 'Choose an emoji' })).toBeInTheDocument()
    await userEvent.keyboard('{Escape}')
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })

  it('removes the emoji', async () => {
    render(<Harness start="🚀" />)
    await userEvent.click(screen.getByRole('button', { name: 'Remove the emoji' }))
    expect(screen.getByLabelText('Icon')).toHaveValue('')
  })
})
