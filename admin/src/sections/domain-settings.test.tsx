/**
 * A domain's settings beside the server's: its Web address (its own or the default, where it comes from, Sign in
 * only there, and what the address needs to answer), the server default shown on the domain's page and the domains
 * that replace it listed on the server's, domains on an install without a mail server, deleting a domain from its
 * Overview, and a mailbox's sessions.
 */
import { cleanup, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  ApiError,
  addDomain,
  checkAdminHosts,
  getOverview,
  getSettings,
  listBrands,
  listDomains,
  listProviders,
  listSystemAddresses,
  listSystemMailboxes,
  listUserSessions,
  listUsers,
  putSetting,
  removeDomain,
  signOutUser,
} from '@eigenpost/api'
import type { AccessDomain, AccessSetting, OperatorSettingKey, OperatorSettings, Setting } from '@eigenpost/api/types'
import { access, currentUrl, domain, pageLocation, renderApp, renderPage, signedInAdmin } from '@/test-render'
import { DomainWebAddressSection } from '@/sections/domain-look'
import { DomainAddAccountsSection } from '@/sections/domain-access-section'
import { DomainsSection } from '@/sections/domains-section'
import { WebAddressSection } from '@/sections/settings-section'
import { SystemEmailsSection } from '@/sections/system-emails-section'
import { MailboxSessions } from '@/sections/user-sessions-dialog'
import { domainEntry, webmailAddress, withDomainEntry } from '@/access-domain'

vi.mock('@eigenpost/api', () => import('@/test-api').then((m) => m.mockedApi()))

const setup = () => userEvent.setup({ pointerEventsCheck: 0 })

function entry(name: string, rest: Partial<AccessDomain> = {}): AccessDomain {
  return { domain: name, signInAt: [], add: null, blocklist: [], webmail: null, signInOnlyThere: false, ...rest }
}

function settings(domains: AccessDomain[] = []): OperatorSettings {
  const rules = access()
  return {
    assistants: { value: { enabled: true }, source: 'default', fileSet: false },
    mailServers: { value: { default: null, domains: [] }, source: 'default', fileSet: false },
    webmail: { value: { url: 'https://mail.example.org' }, source: 'dashboard', fileSet: false },
    systemMail: {
      value: { address: 'eigenpost@example.org', name: '', mailbox: '', smtp: { host: 'smtp.example.org', port: 587, tls: 'starttls' }, username: '', passwordSet: false, invitations: { address: '', mailbox: '', username: '', passwordSet: false } },
      source: 'dashboard',
      fileSet: false,
    },
    adminHosts: { value: { hosts: ['admin.example.org'] }, source: 'dashboard', fileSet: false },
    access: { ...rules, value: { ...rules.value, domains } },
    humanCheck: { value: { siteKey: '', secretSet: false }, source: 'default', fileSet: false },
    versionCheck: { value: { enabled: true }, source: 'default', fileSet: false },
  }
}

/** What the last save of `access` sent. */
function sentAccess(): AccessSetting {
  const call = vi.mocked(putSetting).mock.calls.filter(([key]) => key === 'access').at(-1)
  if (call === undefined) throw new Error('access not saved')
  return call[1] as AccessSetting
}

function webAddressPage({ bundled = true } = {}) {
  return renderPage(<DomainWebAddressSection />, '/domains/example.com/web-address', {
    bundled,
    route: '/domains/:domain/web-address',
    app: { publicAddresses: { ipv4: '203.0.113.10', ipv6: null } },
  })
}

beforeEach(() => {
  vi.clearAllMocks()
  localStorage.clear()
  vi.mocked(listDomains).mockResolvedValue([domain('example.com', { webmail: 'https://mail.example.org', webmailSource: 'server' })])
  vi.mocked(getSettings).mockResolvedValue(settings())
  vi.mocked(putSetting).mockImplementation(async (_key: OperatorSettingKey, value: unknown) => ({ value, source: 'dashboard', fileSet: false }) as Setting<never>)
  vi.mocked(checkAdminHosts).mockResolvedValue([])
  vi.mocked(listProviders).mockResolvedValue([])
  // Whether the address reaches this server is asked of the host itself.
  vi.stubGlobal('fetch', vi.fn(async () => new Response(null)))
})

afterEach(() => {
  // Unmount first, so a host probe a screen starts as the test ends still gets its stand-in.
  cleanup()
  vi.unstubAllGlobals()
})

describe('A domain’s web address: the stored entry', () => {
  it('takes https:// and a host alone, the scheme added when left out', () => {
    expect(webmailAddress('Mail.Example.com')).toBe('https://mail.example.com')
    expect(webmailAddress('https://mail.example.com/')).toBe('https://mail.example.com')
    expect(webmailAddress('http://x')).toBeNull()
    expect(webmailAddress('https://x/path')).toBeNull()
    expect(webmailAddress('')).toBeNull()
  })

  it('replaces the entry in its place, and leaves out an empty one only beside a mail server', () => {
    const value = { rules: [], blocklist: [], domains: [entry('example.com', { webmail: 'https://mail.example.com' }), entry('example.net', { blocklist: ['bob@example.net'] })] }
    const cleared = { ...domainEntry(value, 'example.com'), webmail: null }
    expect(withDomainEntry(value, cleared, true).domains.map((item) => item.domain)).toEqual(['example.net'])
    expect(withDomainEntry(value, cleared, false).domains).toEqual([cleared, value.domains[1]])
    const added = { ...domainEntry(value, 'example.edu'), signInOnlyThere: true }
    expect(withDomainEntry(value, added, true).domains.at(-1)).toEqual(added)
  })
})

describe('A domain’s web address: the page', () => {
  it('shows the address in force and where it comes from, beside the server default', async () => {
    vi.mocked(listDomains).mockResolvedValue([domain('example.com', { webmail: 'https://webmail.example.org', webmailSource: 'file' })])
    webAddressPage()
    expect(await screen.findByText('https://webmail.example.org')).toBeInTheDocument()
    expect(screen.getByText('Operator default')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'https://mail.example.org' })).toHaveAttribute('href', '/web-address')
    expect(screen.getByRole('radio', { name: 'Use the server default' })).toBeChecked()
  })

  it('sets its own address, keeping the rest of its entry and every other domain', async () => {
    const user = setup()
    vi.mocked(getSettings).mockResolvedValue(settings([entry('example.net', { signInAt: ['https://mail.example.net'] }), entry('example.com', { blocklist: ['bob@example.com'] })]))
    webAddressPage()
    await user.click(await screen.findByRole('radio', { name: 'Set for example.com' }))
    const field = screen.getByLabelText('Address')
    await user.clear(field)
    await user.type(field, 'mail.example.com')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(putSetting).toHaveBeenCalled())
    expect(sentAccess().domains).toEqual([
      entry('example.net', { signInAt: ['https://mail.example.net'] }),
      entry('example.com', { blocklist: ['bob@example.com'], webmail: 'https://mail.example.com' }),
    ])
    // The address in force is the domain list's to say.
    await waitFor(() => expect(listDomains).toHaveBeenCalledTimes(2))
  })

  it('goes back to the default, and limits sign-in to the address in force', async () => {
    const user = setup()
    vi.mocked(listDomains).mockResolvedValue([domain('example.com', { webmail: 'https://mail.example.com', webmailSource: 'domain' })])
    vi.mocked(getSettings).mockResolvedValue(settings([entry('example.com', { webmail: 'https://mail.example.com', add: [] })]))
    webAddressPage()
    expect(await screen.findByRole('radio', { name: 'Set for example.com' })).toBeChecked()
    await user.click(screen.getByRole('radio', { name: 'Use the server default' }))
    await user.click(screen.getByRole('checkbox', { name: 'Sign in only there' }))
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(putSetting).toHaveBeenCalled())
    expect(sentAccess().domains).toEqual([entry('example.com', { add: [], webmail: null, signInOnlyThere: true })])
  })

  it.each(['http://x', 'https://x/path'])('refuses %s before saving, focusing the field', async (typed) => {
    const user = setup()
    webAddressPage()
    await user.click(await screen.findByRole('radio', { name: 'Set for example.com' }))
    const field = screen.getByLabelText('Address')
    await user.clear(field)
    await user.type(field, typed)
    await user.click(screen.getByRole('button', { name: 'Save' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('Enter an https address, such as https://mail.example.com')
    expect(field).toHaveFocus()
    expect(putSetting).not.toHaveBeenCalled()
  })

  it('says so when the server refuses the address', async () => {
    const user = setup()
    vi.mocked(putSetting).mockRejectedValue(new ApiError({ status: 400, code: 'invalid_request', message: 'bad', field: 'domains[0].webmail' }))
    webAddressPage()
    await user.click(await screen.findByRole('radio', { name: 'Set for example.com' }))
    const field = screen.getByLabelText('Address')
    await user.clear(field)
    await user.type(field, 'https://mail.example.com')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    expect(await screen.findByText('Enter an https address, such as https://mail.example.com')).toBeInTheDocument()
    expect(field).toHaveAttribute('aria-invalid', 'true')
  })

  it('shows the record the address needs and whether it reaches this server', async () => {
    const user = setup()
    vi.mocked(checkAdminHosts).mockResolvedValue([{ host: 'mail.example.com', ok: true, addresses: ['203.0.113.10'] }])
    webAddressPage()
    await user.click(await screen.findByRole('radio', { name: 'Set for example.com' }))
    const field = screen.getByLabelText('Address')
    await user.clear(field)
    await user.type(field, 'https://mail.example.com')
    const records = await screen.findByRole('region', { name: 'DNS records' })
    expect(within(records).getByText('mail.example.com')).toBeInTheDocument()
    expect(within(records).getByText('203.0.113.10')).toBeInTheDocument()
    const reach = screen.getByRole('region', { name: 'Reaches this server' })
    await waitFor(() => expect(reach).toHaveTextContent('Points here'))
    await waitFor(() => expect(reach).toHaveTextContent('Reachable'))
  })

  it('keeps the entry of a domain without a mail server here, even with nothing of its own', async () => {
    const user = setup()
    vi.mocked(listDomains).mockResolvedValue([domain('example.com', { webmail: 'https://mail.example.com', webmailSource: 'domain' })])
    vi.mocked(getSettings).mockResolvedValue(settings([entry('example.com', { webmail: 'https://mail.example.com' })]))
    webAddressPage({ bundled: false })
    await user.click(await screen.findByRole('radio', { name: 'Use the server default' }))
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(putSetting).toHaveBeenCalled())
    expect(sentAccess().domains).toEqual([entry('example.com')])
  })
})

describe('Server defaults and the domains that replace them', () => {
  it('lists the domains with an address of their own on the server’s Web address, each a link to theirs', async () => {
    vi.mocked(listDomains).mockResolvedValue([
      domain('example.com', { webmailSource: 'domain' }),
      domain('example.net', { webmailSource: 'file' }),
      domain('example.org', { webmailSource: 'server' }),
    ])
    renderPage(<WebAddressSection />, '/web-address')
    expect(await screen.findByText('Set differently on:')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'example.com' })).toHaveAttribute('href', '/domains/example.com/web-address')
    expect(screen.getByRole('link', { name: 'example.net' })).toHaveAttribute('href', '/domains/example.net/web-address')
    expect(screen.queryByRole('link', { name: 'example.org' })).not.toBeInTheDocument()
  })

  it('shows the server’s answer on a domain’s Accounts they can add, with Use the server default', async () => {
    renderPage(<DomainAddAccountsSection />, '/domains/example.com/add-accounts', { route: '/domains/:domain/add-accounts' })
    expect(await screen.findByText('Server default:')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Any mail account' })).toHaveAttribute('href', '/add-accounts')
    expect(screen.getByRole('radio', { name: 'Use the server default' })).toBeChecked()
  })

  it('lists the domains whose own noreply sends their mail on the server’s System mail', async () => {
    vi.mocked(listDomains).mockResolvedValue([domain('example.com'), domain('example.net')])
    vi.mocked(listSystemMailboxes).mockResolvedValue([])
    vi.mocked(listSystemAddresses).mockImplementation(async (name) => [
      { kind: 'noreply', address: `noreply@${name}`, state: name === 'example.com' ? 'ready' : 'missing', deliverTo: [], problem: '' },
    ])
    renderPage(<SystemEmailsSection />, '/system-mail')
    expect(await screen.findByRole('link', { name: 'example.com' })).toHaveAttribute('href', '/domains/example.com/system-addresses')
    expect(screen.queryByRole('link', { name: 'example.net' })).not.toBeInTheDocument()
  })
})

describe('Domains without a mail server here', () => {
  it('lists, adds and opens them, with their brand and web address', async () => {
    const user = setup()
    signedInAdmin({ app: { bundled: false, version: null }, domains: [domain('example.com', { ready: null, webmail: 'https://mail.example.com', webmailSource: 'domain' })] })
    vi.mocked(listBrands).mockResolvedValue([])
    vi.mocked(addDomain).mockResolvedValue({ ...domain('example.net', { ready: null }), routedElsewhere: false })
    renderApp('/domains')
    const table = await screen.findByRole('table', { name: 'Domains' })
    expect(within(table).getByText('https://mail.example.com')).toBeInTheDocument()
    expect(within(table).queryByText('Status')).not.toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Add domain' }))
    const dialog = await screen.findByRole('dialog', { name: 'New domain' })
    await user.type(within(dialog).getByLabelText('Domain'), 'example.net')
    vi.mocked(listDomains).mockResolvedValue([domain('example.com'), domain('example.net')])
    await user.click(within(dialog).getByRole('button', { name: 'Add domain' }))
    await waitFor(() => expect(addDomain).toHaveBeenCalledWith('example.net'))
    await waitFor(() => expect(currentUrl().pathname).toBe('/domains/example.net'))
  })

  it('deletes one, and offers Suspend disabled with the reason', async () => {
    const user = setup()
    vi.mocked(listBrands).mockResolvedValue([])
    vi.mocked(removeDomain).mockResolvedValue(undefined)
    renderPage(<DomainsSection />, '/domains', { bundled: false })
    await user.click(await screen.findByRole('button', { name: 'Actions for example.com' }))
    const suspend = await screen.findByRole('menuitem', { name: /Suspend…/ })
    expect(suspend).toHaveAttribute('aria-disabled', 'true')
    expect(within(suspend).getByText('Needs the mail server on this machine')).toBeInTheDocument()
    await user.click(screen.getByRole('menuitem', { name: 'Delete…' }))
    const dialog = await screen.findByRole('dialog', { name: /example\.com/ })
    expect(dialog).toHaveTextContent('Its web address and sign-in settings are removed with it.')
    await user.type(within(dialog).getByLabelText('Type the domain to confirm'), 'example.com')
    await user.click(within(dialog).getByRole('button', { name: 'Delete domain' }))
    await waitFor(() => expect(removeDomain).toHaveBeenCalledWith('example.com'))
  })
})

describe('A domain’s Overview', () => {
  it('lands on the domain list after deleting the domain', async () => {
    const user = setup()
    signedInAdmin({ domains: [domain('example.com')] })
    vi.mocked(listBrands).mockResolvedValue([])
    vi.mocked(getOverview).mockResolvedValue({ counts: { domains: 1, mailboxes: 0, aliases: 0, administrators: 1, queued: 0 }, attention: [], version: 'v0.0.15' })
    vi.mocked(removeDomain).mockResolvedValue(undefined)
    renderApp('/domains/example.com')
    await user.click(await screen.findByRole('button', { name: 'Actions for example.com' }))
    await user.click(await screen.findByRole('menuitem', { name: 'Delete…' }))
    const dialog = await screen.findByRole('dialog', { name: /example\.com/ })
    vi.mocked(listDomains).mockResolvedValue([])
    await user.type(within(dialog).getByLabelText('Type the domain to confirm'), 'example.com')
    await user.click(within(dialog).getByRole('button', { name: 'Delete domain' }))
    await waitFor(() => expect(currentUrl().pathname).toBe('/domains'))
  })
})

describe('A mailbox’s sessions', () => {
  it('lists where its person is signed in, and signs them out everywhere after asking', async () => {
    const user = setup()
    vi.mocked(listUsers).mockResolvedValue([{ id: 'u2', address: 'bob@example.com', administrator: false, twoFactor: false, twoFactorOnServer: false, createdAt: '2026-12-01T10:00:00Z' }])
    vi.mocked(listUserSessions).mockResolvedValue([{ id: 's1', device: 'Firefox on Linux', lastAddress: '198.51.100.7', lastActiveAt: '2026-12-17T09:00:00Z', createdAt: '2026-12-16T09:00:00Z', current: false }])
    vi.mocked(signOutUser).mockResolvedValue(undefined)
    renderPage(<MailboxSessions address="bob@example.com" />, '/domains/example.com/mailboxes/bob%40example.com/security')
    expect(await screen.findByText('Firefox on Linux')).toBeInTheDocument()
    expect(listUserSessions).toHaveBeenCalledWith('u2')
    await user.click(screen.getByRole('button', { name: 'Sign out everywhere' }))
    const dialog = await screen.findByRole('alertdialog', { name: 'Sign bob@example.com out everywhere?' })
    await user.click(within(dialog).getByRole('button', { name: 'Sign out everywhere' }))
    await waitFor(() => expect(signOutUser).toHaveBeenCalledWith('u2'))
    expect(pageLocation().pathname).toBe('/domains/example.com/mailboxes/bob%40example.com/security')
  })

  it('says it isn’t signed in when nobody ever signed in with it', async () => {
    vi.mocked(listUsers).mockResolvedValue([])
    renderPage(<MailboxSessions address="carol@example.com" />, '/')
    expect(await screen.findByText('Not signed in')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Sign out everywhere' })).not.toBeInTheDocument()
  })
})
