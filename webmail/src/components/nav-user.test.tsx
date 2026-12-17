import { render, screen, fireEvent, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter, Route, Routes } from 'react-router'
import { NavUser } from '@/components/nav-user'
import { AccountSwitchContext } from '@/context/account-switch-context'
import { SidebarProvider } from '@eigenpost/ui/components/sidebar'
import type { UseAccountsResult } from '@/hooks/use-accounts'
import type { SessionContextValue } from '@/context/session-context'

vi.mock('@/hooks/use-accounts', () => ({
  useAccounts: vi.fn(),
}))

vi.mock('@/hooks/use-session', () => ({
  useSession: vi.fn(),
}))

// The client itself, which `@/lib/api` re-exports: the add-account dialog's provider hook comes
// from the shared session package and imports it directly.
vi.mock('@eigenpost/api', async () => {
  const actual = await vi.importActual<typeof import('@eigenpost/api')>('@eigenpost/api')
  return {
    ...actual,
    logout: vi.fn(),
    // No providers set up here.
    getAuthOptions: () =>
      Promise.resolve({ forgotPassword: false, providers: [], signIn: [], addAccount: [], turnstile: null, passkeys: false }),
  }
})

vi.mock('@/lib/push', () => ({
  signOutDevice: vi.fn(() => Promise.resolve()),
}))

import { useAccounts } from '@/hooks/use-accounts'
import { useSession } from '@/hooks/use-session'
import { logout } from '@/lib/api'
import { signOutDevice } from '@/lib/push'

const mockedUseAccounts = vi.mocked(useAccounts)
const mockedUseSession = vi.mocked(useSession)

function makeAccountsResult(overrides: Partial<UseAccountsResult>): UseAccountsResult {
  return {
    data: [],
    error: null,
    loading: false,
    refetch: vi.fn(),
    ...overrides,
  }
}

function makeSessionResult(overrides: Partial<SessionContextValue>): SessionContextValue {
  return {
    session: { status: 'authenticated', userId: 'user-1', isAdministrator: false, twoFactorEnabled: false },
    activeAccountId: 'acct-1',
    setAuthenticated: vi.fn(),
    setTwoFactorPending: vi.fn(),
    setUnauthenticated: vi.fn(),
    setActiveAccountId: vi.fn(),
    adoptAccounts: vi.fn(),
    setTwoFactorEnabled: vi.fn(),
    ...overrides,
  }
}

function renderNavUser() {
  return render(
    <SidebarProvider>
      <MemoryRouter initialEntries={['/']}>
        <Routes>
          <Route path="/" element={<NavUser />} />
          <Route path="/settings" element={<div>Settings screen</div>} />
          <Route path="/settings/accounts/:accountId" element={<div>Account detail screen</div>} />
          <Route path="/settings/accounts" element={<div>Accounts screen</div>} />
        </Routes>
      </MemoryRouter>
    </SidebarProvider>,
  )
}

function openMenu() {
  fireEvent.click(screen.getByRole('button', { name: /alice/i }))
}

describe('NavUser', () => {
  beforeEach(() => {
    vi.mocked(logout).mockReset()
    vi.mocked(signOutDevice).mockReset().mockResolvedValue(undefined)
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('shows a display name derived from the active account email', () => {
    mockedUseAccounts.mockReturnValue(
      makeAccountsResult({
        data: [{ id: 'acct-1', imapUsername: 'alice@example.com', isPrimary: true, credentialStatus: 'ok' }],
      }),
    )
    mockedUseSession.mockReturnValue(
      makeSessionResult({
        session: { status: 'authenticated', userId: 'user-1', isAdministrator: true, twoFactorEnabled: false },
        activeAccountId: 'acct-1',
      }),
    )

    renderNavUser()
    openMenu()

    expect(screen.getAllByText('Alice').length).toBeGreaterThan(0)
    expect(screen.getAllByText('alice@example.com').length).toBeGreaterThan(0)
  })

  it('opens the open account\'s settings from its gear', () => {
    mockedUseAccounts.mockReturnValue(
      makeAccountsResult({
        data: [{ id: 'acct-1', imapUsername: 'alice@example.com', isPrimary: true, credentialStatus: 'ok' }],
      }),
    )
    mockedUseSession.mockReturnValue(makeSessionResult({ activeAccountId: 'acct-1' }))

    renderNavUser()
    openMenu()
    fireEvent.click(screen.getByRole('menuitem', { name: 'Account settings' }))

    expect(screen.getByText('Account detail screen')).toBeInTheDocument()
  })

  it('lists other accounts (derived name + email) in the menu and switches on click', () => {
    const setActiveAccountId = vi.fn()
    mockedUseAccounts.mockReturnValue(
      makeAccountsResult({
        data: [
          { id: 'acct-1', imapUsername: 'alice@example.com', isPrimary: true, credentialStatus: 'ok' },
          { id: 'acct-2', imapUsername: 'bob.jones@example.org', isPrimary: false, credentialStatus: 'ok' },
        ],
      }),
    )
    mockedUseSession.mockReturnValue(makeSessionResult({ activeAccountId: 'acct-1', setActiveAccountId }))

    renderNavUser()
    openMenu()

    expect(screen.getByText('Bob Jones')).toBeInTheDocument()
    fireEvent.click(screen.getByText('bob.jones@example.org'))

    expect(setActiveAccountId).toHaveBeenCalledWith('acct-2')
  })

  it('inside a mailbox, switching goes through its requestAccountSwitch', () => {
    const setActiveAccountId = vi.fn()
    const requestAccountSwitch = vi.fn()
    mockedUseAccounts.mockReturnValue(
      makeAccountsResult({
        data: [
          { id: 'acct-1', imapUsername: 'alice@example.com', isPrimary: true, credentialStatus: 'ok' },
          { id: 'acct-2', imapUsername: 'bob@example.com', isPrimary: false, credentialStatus: 'ok' },
        ],
      }),
    )
    mockedUseSession.mockReturnValue(makeSessionResult({ activeAccountId: 'acct-1', setActiveAccountId }))

    render(
      <SidebarProvider>
        <MemoryRouter initialEntries={['/']}>
          <AccountSwitchContext value={requestAccountSwitch}>
            <NavUser />
          </AccountSwitchContext>
        </MemoryRouter>
      </SidebarProvider>,
    )
    openMenu()
    fireEvent.click(screen.getByText('bob@example.com'))

    expect(requestAccountSwitch).toHaveBeenCalledWith('acct-2')
    expect(setActiveAccountId).not.toHaveBeenCalled()
  })

  it('flags an other account with credentialStatus needs_update', () => {
    mockedUseAccounts.mockReturnValue(
      makeAccountsResult({
        data: [
          { id: 'acct-1', imapUsername: 'alice@example.com', isPrimary: true, credentialStatus: 'ok' },
          { id: 'acct-2', imapUsername: 'alice@example.org', isPrimary: false, credentialStatus: 'needs_update' },
        ],
      }),
    )
    mockedUseSession.mockReturnValue(makeSessionResult({ activeAccountId: 'acct-1' }))

    renderNavUser()
    openMenu()

    expect(screen.getByText('needs update')).toBeInTheDocument()
  })

  it('opens the add-account dialog from the menu', () => {
    mockedUseAccounts.mockReturnValue(
      makeAccountsResult({
        data: [{ id: 'acct-1', imapUsername: 'alice@example.com', isPrimary: true, credentialStatus: 'ok' }],
      }),
    )
    mockedUseSession.mockReturnValue(makeSessionResult({ activeAccountId: 'acct-1' }))

    renderNavUser()
    openMenu()
    fireEvent.click(screen.getByRole('menuitem', { name: /add another account/i }))

    expect(screen.getByRole('heading', { name: 'Add account' })).toBeInTheDocument()
  })

  it('navigates to /settings from the menu', () => {
    mockedUseAccounts.mockReturnValue(
      makeAccountsResult({
        data: [{ id: 'acct-1', imapUsername: 'alice@example.com', isPrimary: true, credentialStatus: 'ok' }],
      }),
    )
    mockedUseSession.mockReturnValue(makeSessionResult({ activeAccountId: 'acct-1' }))

    renderNavUser()
    openMenu()
    fireEvent.click(screen.getByRole('menuitem', { name: 'Settings' }))

    expect(screen.getByText('Settings screen')).toBeInTheDocument()
  })

  it('signs out and clears the session even if the request fails', async () => {
    const failure = new Error('offline')
    vi.mocked(logout).mockRejectedValueOnce(failure)
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    const setUnauthenticated = vi.fn()
    mockedUseAccounts.mockReturnValue(
      makeAccountsResult({
        data: [{ id: 'acct-1', imapUsername: 'alice@example.com', isPrimary: true, credentialStatus: 'ok' }],
      }),
    )
    mockedUseSession.mockReturnValue(makeSessionResult({ activeAccountId: 'acct-1', setUnauthenticated }))

    renderNavUser()
    openMenu()
    fireEvent.click(screen.getByRole('menuitem', { name: /sign out/i }))

    await waitFor(() => expect(setUnauthenticated).toHaveBeenCalled())
    expect(warn).toHaveBeenCalledWith(expect.any(String), failure)
  })

  it('ends push on this device before the session', async () => {
    let finishPush = () => {}
    vi.mocked(signOutDevice).mockReturnValueOnce(
      new Promise<void>((resolve) => {
        finishPush = resolve
      }),
    )
    vi.mocked(logout).mockResolvedValueOnce(undefined)
    const setUnauthenticated = vi.fn()
    mockedUseAccounts.mockReturnValue(
      makeAccountsResult({
        data: [{ id: 'acct-1', imapUsername: 'alice@example.com', isPrimary: true, credentialStatus: 'ok' }],
      }),
    )
    mockedUseSession.mockReturnValue(makeSessionResult({ activeAccountId: 'acct-1', setUnauthenticated }))

    renderNavUser()
    openMenu()
    fireEvent.click(screen.getByRole('menuitem', { name: /sign out/i }))

    await waitFor(() => expect(signOutDevice).toHaveBeenCalledTimes(1))
    expect(logout).not.toHaveBeenCalled()
    finishPush()
    await waitFor(() => expect(setUnauthenticated).toHaveBeenCalled())
    expect(logout).toHaveBeenCalledTimes(1)
  })

  it('keeps the three accounts opened last one click away, in list order, the rest under More accounts', () => {
    // The installed app: in a browser tab Ctrl + digit stays the browser's.
    Object.defineProperty(navigator, 'standalone', { value: true, configurable: true })
    const at = (minutes: number) => Date.now() - minutes * 60_000
    localStorage.setItem('eigenpost.recentAccounts', JSON.stringify({ 'acct-5': at(1), 'acct-3': at(2), 'acct-4': at(3) }))
    mockedUseAccounts.mockReturnValue(
      makeAccountsResult({
        data: ['alice', 'bob', 'carol', 'dave', 'erin'].map((name, i) => ({
          id: `acct-${i + 1}`,
          imapUsername: `${name}@example.com`,
          isPrimary: i === 0,
          credentialStatus: 'ok' as const,
        })),
      }),
    )
    mockedUseSession.mockReturnValue(makeSessionResult({ activeAccountId: 'acct-1' }))

    renderNavUser()
    openMenu()

    const shown = screen.getAllByText(/@example\.com$/).map((node) => node.textContent)
    expect(shown).toEqual(['alice@example.com', 'carol@example.com', 'dave@example.com', 'erin@example.com'])
    // Each one's Ctrl + digit is its place in the accounts list, the open one's too.
    expect(screen.getAllByText(/^Ctrl\+\d$/).map((node) => node.textContent)).toEqual(['Ctrl+1', 'Ctrl+3', 'Ctrl+4', 'Ctrl+5'])
    fireEvent.click(screen.getByRole('menuitem', { name: /More accounts/ }))
    expect(screen.getByText('Accounts screen')).toBeInTheDocument()
    localStorage.removeItem('eigenpost.recentAccounts')
    Reflect.deleteProperty(navigator, 'standalone')
  })

  it('shows no account keys in a browser tab', () => {
    mockedUseAccounts.mockReturnValue(
      makeAccountsResult({
        data: [
          { id: 'acct-1', imapUsername: 'alice@example.com', isPrimary: true, credentialStatus: 'ok' },
          { id: 'acct-2', imapUsername: 'bob@example.com', isPrimary: false, credentialStatus: 'ok' },
        ],
      }),
    )
    mockedUseSession.mockReturnValue(makeSessionResult({ activeAccountId: 'acct-1' }))

    renderNavUser()
    openMenu()

    expect(screen.getByText('bob@example.com')).toBeInTheDocument()
    expect(screen.queryByText(/^Ctrl\+\d$/)).toBeNull()
  })
})

