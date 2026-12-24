import { fireEvent, render, screen } from '@testing-library/react'
import { useState } from 'react'
import { describe, expect, it } from 'vitest'
import '../i18n'
import { fromImage, ImagesField, type ImageForm } from './ImagesField'

function Harness({ initial }: { initial: ImageForm[] }) {
  const [value, setValue] = useState(initial)
  return <ImagesField value={value} onChange={setValue} fileLayout={false} />
}

describe('ImagesField', () => {
  it('asks for the file and the key of a new image', () => {
    render(<Harness initial={[]} />)
    fireEvent.click(screen.getByRole('button', { name: 'Watch an image' }))
    expect(screen.getByLabelText('File, in the folder of the first stage app')).toHaveValue('image.yaml')
    expect(screen.getByLabelText('Key in the YAML app')).toHaveValue('image.tag')
  })

  it('never shows a saved password, only that there is one', () => {
    const saved = fromImage({ name: 'api', repository: 'ghcr.io/acme/api', secretRef: { name: 'x' }, policy: { semver: '^1' }, write: { key: 'tag' } })
    render(<Harness initial={[saved]} />)
    const password = screen.getByLabelText('Password or token api')
    expect(password).toHaveValue('')
    expect(password).toHaveAttribute('placeholder', 'Saved. Type to replace it')
    expect(screen.getByRole('checkbox', { name: 'Remove the saved credential' })).not.toBeChecked()
  })
})
