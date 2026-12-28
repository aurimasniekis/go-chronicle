import { fireEvent, render, screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { ActionFilter } from './ActionFilter'

describe('ActionFilter', () => {
  const type = (text: string, value = '') => {
    const onChange = vi.fn()
    render(<ActionFilter value={value} known={[]} onChange={onChange} />)
    const field = screen.getByRole('combobox', { name: 'Action' })
    fireEvent.change(field, { target: { value: text } })
    fireEvent.blur(field)
    return { field, onChange }
  }

  it('applies the name of an action', () => {
    expect(type(' user.update ').onChange).toHaveBeenCalledWith('user.update')
  })

  it.each(['', 'user'])('shows the applied filter %o again in place of text that names no action', (value) => {
    const { field, onChange } = type('User.Update', value)
    expect(field).toHaveValue(value)
    expect(onChange).not.toHaveBeenCalled()
  })
})
