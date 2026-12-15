import { fireEvent, render, screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { Notice } from './notice'

describe('Notice', () => {
  it.each([
    ['danger', 'alert'],
    ['warning', 'alert'],
    ['success', 'status'],
    ['neutral', 'status'],
  ] as const)('%s renders as %s', (tone, role) => {
    render(<Notice tone={tone}>Hello</Notice>)
    const notice = screen.getByRole(role)
    expect(notice).toHaveTextContent('Hello')
    expect(notice).toHaveAttribute('data-tone', tone)
  })

  it('takes a role override', () => {
    render(
      <Notice tone="danger" role="status">
        Down
      </Notice>,
    )
    expect(screen.getByRole('status')).toHaveTextContent('Down')
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  })

  it('has no close button without onClose', () => {
    render(<Notice tone="neutral">Hi</Notice>)
    expect(screen.queryByRole('button')).not.toBeInTheDocument()
  })

  it('renders a Dismiss button with onClose and calls it', () => {
    const onClose = vi.fn()
    render(
      <Notice tone="success" onClose={onClose}>
        Saved
      </Notice>,
    )
    fireEvent.click(screen.getByRole('button', { name: 'Dismiss' }))
    expect(onClose).toHaveBeenCalledTimes(1)
  })
})
