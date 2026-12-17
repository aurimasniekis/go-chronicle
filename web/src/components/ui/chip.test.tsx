import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MapPin } from 'lucide-react'
import { describe, expect, it, vi } from 'vitest'
import { Chip } from './chip'

describe('Chip', () => {
  it('renders the label with the tone styling', () => {
    render(<Chip tone="danger">High</Chip>)
    const chip = screen.getByText('High').parentElement!
    expect(chip.className).toContain('bg-danger-soft')
    expect(chip.className).toContain('text-danger-fg')
  })

  it('defaults to the neutral tone', () => {
    render(<Chip>Groceries</Chip>)
    expect(screen.getByText('Groceries').parentElement!.className).toContain('bg-elevated')
  })

  it('renders a decorative leading icon and dot', () => {
    const { container } = render(
      <Chip tone="success" icon={MapPin} dot>
        Trader Joe’s
      </Chip>,
    )
    expect(container.querySelector('svg')).toHaveAttribute('aria-hidden', 'true')
    expect(container.querySelector('[data-slot="dot"]')!.className).toContain('bg-success')
  })

  it('tags render muted, without a wash', () => {
    render(<Chip tone="tag">#plumbing</Chip>)
    const chip = screen.getByText('#plumbing').parentElement!
    expect(chip.className).toContain('text-muted')
    expect(chip.className).toContain('bg-transparent')
  })

  it('is removable with an accessible button', async () => {
    const onRemove = vi.fn()
    render(
      <Chip tone="primary" onRemove={onRemove}>
        project=home
      </Chip>,
    )
    await userEvent.click(screen.getByRole('button', { name: 'Remove project=home' }))
    expect(onRemove).toHaveBeenCalledTimes(1)
  })

  it('has no remove button unless asked', () => {
    render(<Chip>Static</Chip>)
    expect(screen.queryByRole('button')).toBeNull()
  })
})
