import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import i18n from 'i18next'
import { useState } from 'react'
import { I18nextProvider } from 'react-i18next'
import { describe, expect, it, vi } from 'vitest'
import { resources } from '../i18n'
import { SelectInput } from './SelectInput'

const options = [{ value: 'a', label: 'Alpha' }, { value: 'b', label: 'Beta' }, { value: 'c', label: 'Gamma' }]

async function setup(onPick = vi.fn(), onSubmit = vi.fn()) {
  const instance = i18n.createInstance()
  await instance.init({ resources, lng: 'en', fallbackLng: 'en', interpolation: { escapeValue: false } })
  function Host() {
    const [value, setValue] = useState('b')
    return (
      <form onSubmit={(e) => { e.preventDefault(); onSubmit() }}>
        <SelectInput label="Letter" value={value} options={options} onChange={(v) => { setValue(v); onPick(v) }} />
      </form>
    )
  }
  render(<I18nextProvider i18n={instance}><Host /></I18nextProvider>)
  return screen.getByRole('combobox', { name: 'Letter' })
}

function Free({ onPick }: { onPick: (v: string) => void }) {
  const [value, setValue] = useState('*')
  return <SelectInput creatable label="Namespace" value={value} options={[{ value: '*', label: 'All (*)' }]} onChange={(v) => { setValue(v); onPick(v) }} />
}

describe('SelectInput', () => {
  it('uses a word that is not in the list, one at a time, when it is creatable', async () => {
    const instance = i18n.createInstance()
    await instance.init({ resources, lng: 'en', fallbackLng: 'en', interpolation: { escapeValue: false } })
    const onPick = vi.fn()
    render(<I18nextProvider i18n={instance}><Free onPick={onPick} /></I18nextProvider>)
    const field = screen.getByRole('combobox', { name: 'Namespace' })
    expect(field).toHaveValue('All (*)')
    await userEvent.click(field)
    await userEvent.type(field, 'shop')
    await userEvent.click(screen.getByRole('option', { name: 'Use “shop”' }))
    expect(onPick).toHaveBeenCalledWith('shop')
    expect(field).toHaveValue('shop')
    // Back to the list: the typed word is a value, not an option, so only "All" is offered.
    await userEvent.click(field)
    expect(screen.getAllByRole('option').map((o) => o.textContent)).toEqual(['All (*)'])
  })

  it('shows the picked option, opens with every option and checks the picked one', async () => {
    const field = await setup()
    expect(field).toHaveValue('Beta')
    await userEvent.click(field)
    const list = screen.getByRole('listbox', { name: 'Letter' })
    expect(within(list).getAllByRole('option').map((o) => o.textContent)).toEqual(['Alpha', 'Beta', 'Gamma'])
    expect(within(list).getByRole('option', { name: 'Beta' })).toHaveAttribute('aria-selected', 'true')
  })

  it('picks with a click and closes', async () => {
    const onPick = vi.fn()
    const field = await setup(onPick)
    await userEvent.click(field)
    await userEvent.click(screen.getByRole('option', { name: 'Gamma' }))
    expect(onPick).toHaveBeenCalledWith('c')
    expect(field).toHaveValue('Gamma')
    expect(screen.queryByRole('listbox')).toBeNull()
  })

  it('filters by typing and picks with Enter, but Enter in a closed field submits the form', async () => {
    const onPick = vi.fn()
    const onSubmit = vi.fn()
    const field = await setup(onPick, onSubmit)
    await userEvent.click(field)
    await userEvent.type(field, 'gam')
    expect(screen.getAllByRole('option')).toHaveLength(1)
    await userEvent.keyboard('{Enter}')
    expect(onPick).toHaveBeenCalledWith('c')
    expect(onSubmit).not.toHaveBeenCalled()
    await userEvent.keyboard('{Enter}')
    expect(onSubmit).toHaveBeenCalled()
  })

  it('moves with the arrows and closes with Escape without changing the value', async () => {
    const onPick = vi.fn()
    const field = await setup(onPick)
    await userEvent.click(field)
    await userEvent.keyboard('{ArrowDown}{Escape}')
    expect(screen.queryByRole('listbox')).toBeNull()
    expect(onPick).not.toHaveBeenCalled()
    expect(field).toHaveValue('Beta')
    // The first arrow opens the list on the picked one (Beta); the next two go to Gamma and wrap to Alpha.
    await userEvent.keyboard('{ArrowDown}{ArrowDown}{ArrowDown}{Enter}')
    expect(onPick).toHaveBeenCalledWith('a')
  })
})
