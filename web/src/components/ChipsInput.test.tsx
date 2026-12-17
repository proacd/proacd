import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import i18n from 'i18next'
import { useState } from 'react'
import { I18nextProvider } from 'react-i18next'
import { describe, expect, it } from 'vitest'
import { resources } from '../i18n'
import { ChipsInput } from './ChipsInput'

function Harness({ creatable = true }: { creatable?: boolean }) {
  const [value, setValue] = useState<string[]>([])
  return (
    <>
      <ChipsInput value={value} onChange={setValue} label="Groups" suggestions={['alpha', 'beta', 'gamma']} creatable={creatable} />
      <output data-testid="out">{value.join(',')}</output>
    </>
  )
}

async function setup(creatable = true) {
  const instance = i18n.createInstance()
  await instance.init({ resources, lng: 'en', fallbackLng: 'en', interpolation: { escapeValue: false } })
  render(<I18nextProvider i18n={instance}><Harness creatable={creatable} /></I18nextProvider>)
}

describe('ChipsInput', () => {
  it('lists the existing options and lets several be picked, keeping the list open', async () => {
    await setup()
    await userEvent.click(screen.getByRole('combobox'))
    expect(screen.getAllByRole('option').map((o) => o.textContent)).toEqual(['alpha', 'beta', 'gamma'])
    await userEvent.click(screen.getByRole('option', { name: 'alpha' }))
    await userEvent.click(screen.getByRole('option', { name: 'gamma' }))
    expect(screen.getByTestId('out')).toHaveTextContent('alpha,gamma')
    expect(screen.getByRole('option', { name: 'alpha' })).toHaveAttribute('aria-selected', 'true')
    await userEvent.click(screen.getByRole('option', { name: 'alpha' }))
    expect(screen.getByTestId('out')).toHaveTextContent(/^gamma$/)
  })

  it('filters while typing and creates a new one', async () => {
    await setup()
    await userEvent.type(screen.getByRole('combobox'), 'be')
    expect(screen.getAllByRole('option').map((o) => o.textContent)).toContain('beta')
    await userEvent.type(screen.getByRole('combobox'), 'ta2{Enter}')
    expect(screen.getByTestId('out')).toHaveTextContent('beta2')
  })

  it('does not create when only existing options are allowed', async () => {
    await setup(false)
    await userEvent.type(screen.getByRole('combobox'), 'nope{Enter}')
    expect(screen.getByTestId('out')).toHaveTextContent(/^$/)
  })
})
