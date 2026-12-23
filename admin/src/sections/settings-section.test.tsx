/**
 * Settings: each card's fields start from the value in force, Save once changed; what an empty list
 * means; the mail server dialog's Test and Find; System emails' sender without sign-in; the admin app's addresses
 * kept on the host in use, their records and their reach; the keys.
 */
import { cleanup, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  ApiError,
  checkAdminHosts,
  findMailServer,
  getSettings,
  getUpgrade,
  listDomains,
  listKeys,
  listSystemMailboxes,
  putSetting,
  rotateKeys,
  startUpgrade,
  testMailServer,
  getVerifyOptions,
  verifyAction,
} from '@eigenpost/api'
import type { MailServer, OperatorSettingKey, OperatorSettings } from '@eigenpost/api/types'
import { access, domain, openOn, renderPage } from '@/test-render'
import { AdminAddressesSection, AssistantsSettingsSection, MailServersSection, UpdatesSection, WebAddressSection } from '@/sections/settings-section'
import { AccessSection } from '@/sections/access-section'
import { KeysSection } from '@/sections/keys-section'
import { SystemEmailsSection } from '@/sections/system-emails-section'

vi.mock('@eigenpost/api', () => import('@/test-api').then((m) => m.mockedApi()))

const SERVER: MailServer = {
  imap: { host: 'imap.example.net', port: 993, tls: 'tls' },
  smtp: { host: 'smtp.example.net', port: 465, tls: 'tls' },
  sieve: null,
}

function settings(): OperatorSettings {
  return {
    assistants: { value: { enabled: true }, source: 'default', fileSet: false },
    mailServers: { value: { default: null, domains: [{ domain: 'example.net', server: SERVER }] }, source: 'dashboard', fileSet: false },
    webmail: { value: { url: 'https://mail.example.org' }, source: 'file', fileSet: true },
    systemMail: {
      value: { address: 'eigenpost@example.org', name: '', mailbox: '', smtp: { host: 'smtp.example.org', port: 587, tls: 'starttls' }, username: 'eigenpost@example.org', passwordSet: true, invitations: { address: '', mailbox: '', username: '', passwordSet: false } },
      source: 'dashboard',
      fileSet: true,
    },
    adminHosts: { value: { hosts: ['admin.example.org'] }, source: 'dashboard', fileSet: false },
    access: access(),
    humanCheck: { value: { siteKey: '', secretSet: false }, source: 'default', fileSet: false },
    versionCheck: { value: { enabled: true }, source: 'default', fileSet: false },
  }
}

// Menus and dialogs animate in; jsdom never ends the animation's pointer-events: none.
const setup = () => userEvent.setup({ pointerEventsCheck: 0 })

/** Saving answers the value as set in the dashboard. */
function savesAsDashboard() {
  vi.mocked(putSetting).mockImplementation(async (_key: OperatorSettingKey, value: unknown) => ({ value, source: 'dashboard', fileSet: false }) as never)
}

beforeEach(() => {
  vi.clearAllMocks()
  localStorage.clear()
  openOn('https://admin.example.org/settings')
  vi.mocked(listDomains).mockResolvedValue([domain('example.org')])
  vi.mocked(getSettings).mockResolvedValue(settings())
  vi.mocked(listKeys).mockResolvedValue({ keys: [{ id: 'k2', createdAt: '2026-11-30T10:00:00Z', active: true, keyset: 'webmail' }, { id: 'k1', createdAt: '2026-01-01T10:00:00Z', active: false, keyset: 'webmail' }], resealing: false, resealFailed: false })
  vi.mocked(checkAdminHosts).mockResolvedValue([{ host: 'admin.example.org', ok: true, addresses: ['203.0.113.10'] }])
  // Whether an admin host reaches this server is asked of the host itself.
  vi.stubGlobal('fetch', vi.fn(async () => new Response(null)))
  savesAsDashboard()
  // Without a bundled server there are no system mailboxes to send from.
  vi.mocked(listSystemMailboxes).mockRejectedValue(new ApiError({ status: 404, code: 'not_supported', message: 'not supported' }))
})

afterEach(() => {
  // Unmount first, so a host probe a screen starts as the test ends still gets its stand-in.
  cleanup()
  vi.unstubAllGlobals()
  openOn('http://localhost:3000/')
})

const PAGES = {
  access: AccessSection,
  assistants: AssistantsSettingsSection,
  mail: () => (
    <>
      <WebAddressSection />
      <MailServersSection />
    </>
  ),
  systemEmails: SystemEmailsSection,
  updates: UpdatesSection,
  adminApp: () => (
    <>
      <AdminAddressesSection />
      <UpdatesSection />
    </>
  ),
  keys: KeysSection,
}

/** One Settings page, or all of them one after another. */
function render({ bundled = false, page }: { bundled?: boolean; page?: keyof typeof PAGES } = {}) {
  const shown = page === undefined ? Object.values(PAGES) : [PAGES[page]]
  return renderPage(
    <>
      {shown.map((Page, index) => (
        <Page key={index} />
      ))}
    </>,
    '/settings',
    { bundled, app: { publicAddresses: { ipv4: '203.0.113.10', ipv6: null } } },
  )
}

function card(name: string) {
  return screen.findByRole('region', { name })
}

describe('Settings: the cards', () => {
  it('says nothing of where a value comes from, and has nothing to reset it with', async () => {
    render()
    const access = await card('Who can use this webmail')
    expect(within(access).queryByText(/server file|dashboard/)).not.toBeInTheDocument()
    // No "Default" badge for a value; the page's own line saying it holds the defaults is fine.
    expect(within(access).queryByText('Default')).not.toBeInTheDocument()
    expect(within(access).queryByRole('button', { name: 'Actions for Who can use this webmail' })).not.toBeInTheDocument()
    expect(within(await card('System emails')).queryByRole('button', { name: 'Actions for System emails' })).not.toBeInTheDocument()
  })

  it('enables Save only once the card changed, then saves its value', async () => {
    const user = setup()
    render({ page: 'assistants' })
    const assistants = await card('Assistants')
    const unchanged = within(assistants).getByRole('button', { name: 'Save' })
    expect(unchanged).toHaveAttribute('aria-disabled', 'true')
    expect(unchanged).toHaveAccessibleDescription('No changes')
    await user.click(within(assistants).getByRole('radio', { name: 'No one' }))
    expect(within(assistants).getByText('Connected assistants will be refused')).toBeInTheDocument()
    const save = within(assistants).getByRole('button', { name: 'Save' })
    expect(save).not.toHaveAttribute('aria-disabled')
    await user.click(save)
    await waitFor(() => expect(putSetting).toHaveBeenCalledWith('assistants', { enabled: false }))
  })
})

describe('Settings: mail servers', () => {
  it('is titled for other domains beside the bundled server', async () => {
    render({ bundled: true, page: 'mail' })
    expect(await card('Mail servers for other domains')).toBeInTheDocument()
  })

  it('finds the default servers by a domain, tested, and saves them', async () => {
    const user = setup()
    vi.mocked(findMailServer).mockResolvedValue(SERVER)
    render({ page: 'mail' })
    const mail = await card('Mail servers')
    await user.click(within(mail).getByRole('button', { name: 'Set up mail servers for Any other domain' }))
    const dialog = await screen.findByRole('dialog', { name: 'Mail servers for any other domain' })
    await user.type(within(dialog).getByLabelText('Find from domain'), 'example.net')
    await user.click(within(dialog).getByRole('button', { name: 'Find' }))
    await waitFor(() => expect(findMailServer).toHaveBeenCalledWith('example.net'))
    expect(await within(dialog).findByRole('status')).toHaveTextContent('All servers answer.')
    expect(within(within(dialog).getByRole('group', { name: 'IMAP' })).getByLabelText('Host')).toHaveValue('imap.example.net')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(putSetting).toHaveBeenCalledWith('mailServers', { default: SERVER, domains: [{ domain: 'example.net', server: SERVER }] }))
  })

  it('says when Find finds nothing', async () => {
    const user = setup()
    vi.mocked(findMailServer).mockRejectedValue(new ApiError({ status: 404, code: 'not_found', message: 'not found' }))
    render({ page: 'mail' })
    await user.click(within(await card('Mail servers')).getByRole('button', { name: 'Set up mail servers for Any other domain' }))
    const dialog = await screen.findByRole('dialog', { name: 'Mail servers for any other domain' })
    await user.type(within(dialog).getByLabelText('Find from domain'), 'example.com')
    await user.click(within(dialog).getByRole('button', { name: 'Find' }))
    expect(await within(dialog).findByRole('alert')).toHaveTextContent('No mail server found')
  })

  it('names the server a test could not reach on its fields, and keeps saying so until a test passes', async () => {
    const user = setup()
    vi.mocked(testMailServer).mockResolvedValue({ ok: false, which: 'smtp' })
    render({ page: 'mail' })
    await user.click(within(await card('Mail servers')).getByRole('button', { name: 'Edit mail servers for example.net' }))
    const dialog = await screen.findByRole('dialog', { name: 'Mail servers for example.net' })
    // Test comes before Save.
    const buttons = within(dialog).getAllByRole('button').map((button) => button.textContent)
    expect(buttons.indexOf('Test')).toBeLessThan(buttons.indexOf('Save'))
    await user.click(within(dialog).getByRole('button', { name: 'Test' }))
    expect(await within(dialog).findByText("The SMTP server can't be reached.")).toBeInTheDocument()
    const smtpHost = within(within(dialog).getByRole('group', { name: 'SMTP' })).getByLabelText('Host')
    expect(smtpHost).toHaveAttribute('aria-invalid', 'true')
    expect(smtpHost).toHaveAccessibleDescription("The SMTP server can't be reached.")
    await user.type(smtpHost, 'x')
    expect(within(dialog).getByText("The SMTP server can't be reached.")).toBeInTheDocument()
    vi.mocked(testMailServer).mockResolvedValue({ ok: true, which: null })
    await user.click(within(dialog).getByRole('button', { name: 'Test' }))
    expect(await within(dialog).findByText('All servers answer.')).toBeInTheDocument()
    expect(within(dialog).queryByText("The SMTP server can't be reached.")).not.toBeInTheDocument()
  })

  it('removes a domain’s servers from its row menu, after asking', async () => {
    const user = setup()
    render({ page: 'mail' })
    await user.click(within(await card('Mail servers')).getByRole('button', { name: 'Actions for example.net' }))
    await user.click(await screen.findByRole('menuitem', { name: 'Remove…' }))
    const dialog = await screen.findByRole('alertdialog', { name: 'Remove the mail servers for example.net?' })
    await user.click(within(dialog).getByRole('button', { name: 'Remove' }))
    await waitFor(() => expect(putSetting).toHaveBeenCalledWith('mailServers', { default: null, domains: [] }))
  })
})

describe('Settings: the sender and the webmail address', () => {
  it('sends without signing in when the server needs none', async () => {
    const user = setup()
    render({ page: 'systemEmails' })
    const sender = await card('System emails')
    expect(within(sender).getByText('Password saved')).toBeInTheDocument()
    await user.click(within(sender).getByRole('radio', { name: 'Without signing in' }))
    expect(within(sender).queryByLabelText('User name')).not.toBeInTheDocument()
    await user.click(within(sender).getByRole('button', { name: 'Save' }))
    await waitFor(() =>
      expect(putSetting).toHaveBeenCalledWith('systemMail', {
        address: 'eigenpost@example.org',
        smtp: { host: 'smtp.example.org', port: 587, tls: 'starttls' },
        username: '',
        password: '',
        invitations: { address: '', username: '', password: '' },
      }),
    )
  })

  it('refuses a webmail address that is not https, focusing the field', async () => {
    const user = setup()
    render({ page: 'mail' })
    const webmail = await card('Webmail address')
    const field = within(webmail).getByLabelText('Address')
    await user.clear(field)
    await user.type(field, 'http://mail.example.org')
    // The Mail page saves its sections together, from one Save.
    await user.click(screen.getByRole('button', { name: 'Save' }))
    expect(within(webmail).getByRole('alert')).toHaveTextContent('Use an https:// address.')
    expect(field).toHaveFocus()
    expect(putSetting).not.toHaveBeenCalled()
  })
})

describe('Settings: the admin app’s addresses', () => {
  it('tags the host in use and asks before saving a list without it', async () => {
    const user = setup()
    render({ page: 'adminApp' })
    const hosts = await card('Addresses')
    expect(within(hosts).getByRole('region', { name: 'Admin app addresses' })).toHaveTextContent('admin.example.orgThis page')
    await user.type(within(hosts).getByRole('combobox', { name: 'Admin app addresses' }), 'panel.example.org{Enter}')
    await user.click(within(hosts).getByRole('button', { name: 'Remove admin.example.org' }))
    await user.click(within(hosts).getByRole('button', { name: 'Save' }))
    const dialog = await screen.findByRole('alertdialog', { name: 'Leave out admin.example.org?' })
    expect(dialog).toHaveTextContent('Stops opening the admin app on admin.example.org.')
    expect(putSetting).not.toHaveBeenCalled()
    await user.click(within(dialog).getByRole('button', { name: 'Leave out' }))
    await waitFor(() => expect(putSetting).toHaveBeenCalledWith('adminHosts', { hosts: ['panel.example.org'] }))
  })

  it('refuses to save an empty list, saying why', async () => {
    const user = setup()
    render({ page: 'adminApp' })
    const hosts = await card('Addresses')
    await user.click(within(hosts).getByRole('button', { name: 'Remove admin.example.org' }))
    const save = within(hosts).getByRole('button', { name: 'Save' })
    expect(save).toHaveAttribute('aria-disabled', 'true')
    expect(save).toHaveAccessibleDescription('Add an address')
  })

  it('shows each saved host’s DNS and whether it reaches this server', async () => {
    vi.mocked(getSettings).mockResolvedValue({ ...settings(), adminHosts: { value: { hosts: ['admin.example.org', 'panel.example.org'] }, source: 'dashboard', fileSet: false } })
    vi.mocked(checkAdminHosts).mockResolvedValue([
      { host: 'admin.example.org', ok: true, addresses: ['203.0.113.10'] },
      { host: 'panel.example.org', ok: false, addresses: ['198.51.100.1'] },
    ])
    vi.stubGlobal(
      'fetch',
      vi.fn(async (url: string) => {
        if (url.includes('panel.example.org')) throw new TypeError('Failed to fetch')
        return new Response(null)
      }),
    )
    render({ page: 'adminApp' })
    const status = within(await card('Addresses')).getByRole('region', { name: 'Reaches this server' })
    const rows = within(status).getAllByRole('listitem')
    await waitFor(() => expect(rows[0]).toHaveTextContent('Points here'))
    await waitFor(() => expect(rows[0]).toHaveTextContent('Reachable'))
    await waitFor(() => expect(rows[1]).toHaveTextContent('Points elsewhere198.51.100.1'))
    await waitFor(() => expect(rows[1]).toHaveTextContent('Not reachable yet'))
    expect(checkAdminHosts).toHaveBeenCalledWith(['admin.example.org', 'panel.example.org'])
  })
})

describe('Settings: keys', () => {
  it('lists the keys by when they were made, the active one marked', async () => {
    render({ page: 'keys' })
    const keys = document.body
    const list = await within(keys).findByRole('list', { name: 'Keys' })
    const items = within(list).getAllByRole('listitem')
    expect(items[0]).toHaveTextContent(/Added.*k2.*Active/)
    expect(items[1]).toHaveTextContent(/Added.*k1.*Older/)
  })

  it('says which keyset each key belongs to', async () => {
    vi.mocked(listKeys).mockResolvedValue({
      keys: [
        { id: 'w1', createdAt: '2026-11-30T10:00:00Z', active: true, keyset: 'webmail' },
        { id: 'a1', createdAt: '2026-12-01T10:00:00Z', active: true, keyset: 'admin' },
      ],
      resealing: false,
      resealFailed: false,
    })
    render({ page: 'keys' })
    const list = await screen.findByRole('list', { name: 'Keys' })
    const items = within(list).getAllByRole('listitem')
    expect(items[0]).toHaveTextContent(/Administration · Added.*a1.*Active/)
    expect(items[1]).toHaveTextContent(/Webmail · Added.*w1.*Active/)
  })

  it('rotates after a confirm that says what happens to stored secrets', async () => {
    const user = setup()
    vi.mocked(rotateKeys).mockResolvedValue(undefined)
    render({ page: 'keys' })
    const keys = document.body
    await within(keys).findByRole('list', { name: 'Keys' })
    await user.click(within(keys).getByRole('button', { name: 'Rotate' }))
    const dialog = await screen.findByRole('alertdialog', { name: 'Rotate the keys?' })
    expect(dialog).toHaveTextContent('Stored secrets are resealed with the new key; the old key stays until then. Back up the keys/ folder afterwards')
    expect(rotateKeys).not.toHaveBeenCalled()
    await user.click(within(dialog).getByRole('button', { name: 'Rotate' }))
    await waitFor(() => expect(rotateKeys).toHaveBeenCalled())
    await waitFor(() => expect(listKeys).toHaveBeenCalledTimes(2))
  })

  it('offers Rotate disabled while secrets are being resealed', async () => {
    vi.mocked(listKeys).mockResolvedValue({ keys: [{ id: 'k2', createdAt: '2026-11-30T10:00:00Z', active: true, keyset: 'webmail' }], resealing: true, resealFailed: false })
    render({ page: 'keys' })
    const keys = document.body
    await within(keys).findByRole('list', { name: 'Keys' })
    const rotate = within(keys).getByRole('button', { name: 'Rotate' })
    expect(rotate).toHaveAttribute('aria-disabled', 'true')
    expect(rotate).toHaveAccessibleDescription('Resealing must finish first')
  })
})

describe('Updates: upgrading Eigenpost', () => {
  const notes = 'https://github.com/eigenpost/eigenpost/releases/tag/v1.0.1'
  const running = { kind: 'upgrade', from: '1.0.0', to: '1.0.1', state: 'running', step: 'Images', error: '', started: '2026-12-23T10:00:00Z', ended: null } as const
  const status = { version: '1.0.0', service: true, checked: true, newest: { version: '1.0.1', notes, automatic: true }, operation: null }

  it('verifies who asks, upgrades and shows where it is', async () => {
    vi.mocked(getUpgrade).mockResolvedValueOnce(status).mockResolvedValue({ ...status, operation: running })
    vi.mocked(getVerifyOptions).mockResolvedValue({ methods: ['password'], recoveryAddress: null })
    vi.mocked(verifyAction).mockResolvedValue('grant')
    vi.mocked(startUpgrade).mockResolvedValue(undefined)
    const user = setup()
    render({ page: 'updates' })
    await user.click(await screen.findByRole('button', { name: 'Upgrade to 1.0.1' }))
    await user.type(await screen.findByLabelText('Password'), 'hunter2')
    await user.click(screen.getByRole('button', { name: 'Continue' }))
    expect(startUpgrade).not.toHaveBeenCalled()
    await user.click(await within(await screen.findByRole('dialog')).findByRole('button', { name: 'Upgrade to 1.0.1' }))
    expect(verifyAction).toHaveBeenCalledWith('upgrade', 'password', 'hunter2')
    expect(startUpgrade).toHaveBeenCalledWith('grant')
    expect(await screen.findByRole('heading', { name: 'Upgrading to 1.0.1' })).toBeInTheDocument()
    expect(screen.getByText('Download').closest('li')).toHaveAttribute('aria-current', 'step')
  })

  it('says why a failed one failed, and keeps a major version to the server', async () => {
    vi.mocked(getUpgrade).mockResolvedValue({
      ...status,
      newest: { version: '2.0.0', notes, automatic: false },
      operation: { ...running, state: 'failed', error: 'the webmail did not start', ended: '2026-12-23T10:05:00Z' },
    })
    render({ page: 'updates' })
    const failed = await screen.findByRole('alert')
    expect(failed).toHaveTextContent('The upgrade to 1.0.1 failed.')
    expect(failed).toHaveTextContent('the webmail did not start')
    expect(screen.getByRole('button', { name: /Upgrade to 2.0.0/ })).toHaveAttribute('aria-disabled', 'true')
    expect(screen.getByText(/A new major version/)).toHaveTextContent('eigenpost upgrade')
  })

  it('asks for a new version only on request while the check is off', async () => {
    vi.mocked(getSettings).mockResolvedValue({ ...settings(), versionCheck: { value: { enabled: false }, source: 'dashboard', fileSet: false } })
    vi.mocked(getUpgrade).mockResolvedValue({ ...status, checked: false, newest: null })
    render({ page: 'updates' })
    await setup().click(await screen.findByRole('button', { name: 'Check now' }))
    await waitFor(() => expect(getUpgrade).toHaveBeenLastCalledWith(true))
    expect(vi.mocked(getUpgrade).mock.calls[0]).toEqual([false])
  })
})
