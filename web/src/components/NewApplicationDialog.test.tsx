import { fireEvent, render, screen } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { describe, expect, it, vi } from 'vitest'
import '../i18n'
import { NewApplicationDialog } from './NewApplicationDialog'

const show = (connected: boolean, onManaged = vi.fn(), onRepository = vi.fn()) => {
  render(<MemoryRouter><NewApplicationDialog connected={connected} onManaged={onManaged} onRepository={onRepository} onClose={() => {}} /></MemoryRouter>)
  return { onManaged, onRepository }
}

describe('NewApplicationDialog', () => {
  it('offers both ways', () => {
    const { onManaged, onRepository } = show(true)
    fireEvent.click(screen.getByRole('button', { name: /Managed by ProaCD/ }))
    fireEvent.click(screen.getByRole('button', { name: /From a repository/ }))
    expect(onManaged).toHaveBeenCalledOnce()
    expect(onRepository).toHaveBeenCalledOnce()
  })

  it('says what is missing for ProaCD to manage', () => {
    show(false)
    expect(screen.getByRole('button', { name: /Managed by ProaCD/ })).toHaveProperty('disabled', true)
    expect(screen.getByRole('link').getAttribute('href')).toBe('/repositories')
  })
})
