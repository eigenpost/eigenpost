/** A list's add field: unavailable, it still takes the focus but no typing. */
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'
import { EntryField } from '@/sections/access-rows'

describe('EntryField', () => {
  it('takes no typing while disabled, yet keeps the focus', async () => {
    const user = userEvent.setup()
    const onChange = vi.fn()
    render(<EntryField label="Blocked" placeholder="example.com" value="" choices={[]} none="Type a name" disabled onChange={onChange} onPick={vi.fn()} />)
    const field = screen.getByRole('combobox', { name: 'Blocked' })
    expect(field).toHaveAttribute('aria-disabled', 'true')
    await user.type(field, 'example.net')
    expect(field).toHaveFocus()
    expect(field).toHaveValue('')
    expect(onChange).not.toHaveBeenCalled()
  })
})
