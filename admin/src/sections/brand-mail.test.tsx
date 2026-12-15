/** A brand's mail preview: the picked kind shown as HTML in a sandboxed frame beside its text, and Send to me. */
import { screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError, listAccounts, listBrandMailKinds, previewBrandMail, sendBrandMail } from '@eigenpost/api'
import { ADMIN_ADDRESS, renderPage } from '@/test-render'
import { BrandMail } from '@/sections/brand-mail'

vi.mock('@eigenpost/api', () => import('@/test-api').then((m) => m.mockedApi()))

const setup = () => userEvent.setup({ pointerEventsCheck: 0 })

function open(brandId: string | null = 'b1') {
  renderPage(<BrandMail id="mail" brandId={brandId} unsaved={false} />, '/brands/b1')
}

beforeEach(() => {
  vi.clearAllMocks()
  vi.mocked(listAccounts).mockResolvedValue([{ id: 'a1', imapUsername: ADMIN_ADDRESS, address: ADMIN_ADDRESS, isPrimary: true, credentialStatus: 'ok' }])
  vi.mocked(listBrandMailKinds).mockResolvedValue(['newSignIn', 'reset', 'test'])
  vi.mocked(previewBrandMail).mockImplementation((_id, { kind }) => Promise.resolve({ subject: `Subject of ${kind}`, text: `Text of ${kind}`, html: `<p>HTML of ${kind}</p>` }))
})

describe('Brand mail', () => {
  it('opens on the password reset, HTML in a frame that runs nothing beside the plain text', async () => {
    open()
    expect(await screen.findByText('Subject of reset')).toBeInTheDocument()
    expect(previewBrandMail).toHaveBeenCalledWith('b1', { kind: 'reset' })
    const frame = screen.getByTitle('HTML')
    expect(frame.tagName).toBe('IFRAME')
    expect(frame.getAttribute('sandbox')).toBe('')
    expect(frame.getAttribute('srcdoc')).toBe('<p>HTML of reset</p>')
    expect(screen.getByLabelText('Plain text')).toHaveTextContent('Text of reset')
  })

  it('shows the kind picked', async () => {
    const user = setup()
    open()
    await screen.findByText('Subject of reset')
    await user.click(screen.getByRole('combobox', { name: /Message/ }))
    await user.click(await screen.findByRole('option', { name: 'New sign-in' }))
    expect(await screen.findByText('Subject of newSignIn')).toBeInTheDocument()
    expect(previewBrandMail).toHaveBeenLastCalledWith('b1', { kind: 'newSignIn' })
    expect(screen.getByLabelText('Plain text')).toHaveTextContent('Text of newSignIn')
  })

  it('sends the shown kind to the administrator', async () => {
    const user = setup()
    vi.mocked(sendBrandMail).mockResolvedValue()
    open()
    await screen.findByText('Subject of reset')
    await user.click(screen.getByRole('button', { name: 'Send to me' }))
    expect(sendBrandMail).toHaveBeenCalledWith('b1', { kind: 'reset' })
    expect(await screen.findByRole('status')).toHaveTextContent(ADMIN_ADDRESS)
  })

  it('says when too many were sent', async () => {
    const user = setup()
    vi.mocked(sendBrandMail).mockRejectedValue(new ApiError({ status: 429, code: 'too_many_attempts', message: 'too many attempts', retryAfterSeconds: 40 }))
    open()
    await screen.findByText('Subject of reset')
    await user.click(screen.getByRole('button', { name: 'Send to me' }))
    expect(await screen.findByText('Too many sent. Try again in a minute.')).toBeInTheDocument()
  })

  it('waits for a new brand to be saved', async () => {
    const user = setup()
    open(null)
    expect(screen.getByText('Save the brand to preview its mail')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Send to me' }))
    expect(sendBrandMail).not.toHaveBeenCalled()
    expect(listBrandMailKinds).not.toHaveBeenCalled()
  })
})
