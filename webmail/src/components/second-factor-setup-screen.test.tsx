import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { expect, it, vi } from 'vitest'
import { ApiError, enrollTwoFactor, verifyTwoFactor } from '@/lib/api'
import { SecondFactorSetupScreen } from '@/components/second-factor-setup-screen'

vi.mock('@/hooks/use-session', () => ({ useSession: () => ({ setAuthenticated: vi.fn(), setUnauthenticated: vi.fn() }) }))
vi.mock('@eigenpost/api', async () => {
  const actual = await vi.importActual<typeof import('@eigenpost/api')>('@eigenpost/api')
  return {
    ...actual,
    listFactors: vi.fn().mockRejectedValue(new actual.ApiError({ status: 404, code: 'not_supported', message: 'not supported' })),
    enrollTwoFactor: vi.fn(),
    verifyTwoFactor: vi.fn(),
  }
})

it('sets up an authenticator app for an administrator whose mailbox is elsewhere', async () => {
  vi.mocked(enrollTwoFactor).mockResolvedValue({ provisioningUri: 'otpauth://totp/Eigenpost:a@example.com?secret=ABCDEFGH&issuer=Eigenpost' })
  vi.mocked(verifyTwoFactor)
    .mockRejectedValueOnce(new ApiError({ status: 422, code: 'invalid_code', message: 'wrong code' }))
    .mockResolvedValue({ recoveryCodes: ['AAAA-BBBB'] })
  render(<SecondFactorSetupScreen />)
  await waitFor(() => expect(screen.getByRole('button', { name: 'Email code' })).toHaveAccessibleDescription('This mailbox takes an authenticator app only.'))

  fireEvent.click(screen.getByRole('button', { name: 'Authenticator app' }))
  expect(await screen.findByLabelText('Setup key')).toHaveValue('ABCDEFGH')
  expect(screen.queryByLabelText('Name')).not.toBeInTheDocument()
  fireEvent.change(screen.getByLabelText('Code from the app'), { target: { value: '000000' } })
  fireEvent.click(screen.getByRole('button', { name: 'Add' }))
  expect(await screen.findByRole('alert')).toHaveTextContent("That code wasn't accepted.")
  fireEvent.change(screen.getByLabelText('Code from the app'), { target: { value: '123456' } })
  fireEvent.click(screen.getByRole('button', { name: 'Add' }))
  expect(await screen.findByText('AAAA-BBBB')).toBeInTheDocument()
})
