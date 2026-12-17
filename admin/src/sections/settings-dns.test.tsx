/**
 * Settings → DNS: the page as Manual and as connected (badge, facts, zones, Disconnect), and the connect dialog:
 * Check before Connect, what a check answers, its refusals, and each provider's fields.
 */
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError, checkDns, downloadAuthorizedFile, getDnsSummary, getSettings, listCertificates, listDomains, putSetting, resetSetting } from '@eigenpost/api'
import type { DnsCheck, DnsSetting, DnsSummary, OperatorSettings } from '@eigenpost/api/types'
import { access, domain, externalAccounts, renderPage } from '@/test-render'
import { CertificatesSection, DnsSettingsSection } from '@/sections/settings-dns'
import { formatDay } from '@/format'

vi.mock('@eigenpost/api', () => import('@/test-api').then((m) => m.mockedApi()))

const MANUAL: DnsSetting = { provider: '', fields: {}, tokenSet: false, zones: [], warnings: [] }
const CLOUDFLARE: DnsSetting = { provider: 'cloudflare', fields: {}, tokenSet: true, zones: ['example.org'], warnings: [] }

function settings(dns: DnsSetting): OperatorSettings {
  return {
    signIn: { value: { allow: [], block: [] }, source: 'default', fileSet: false },
    addAccount: { value: { allow: [], block: [] }, source: 'default', fileSet: false },
    assistants: { value: { enabled: true }, source: 'default', fileSet: false },
    mailServers: { value: { default: null, domains: [] }, source: 'default', fileSet: false },
    webmail: { value: { url: 'https://mail.example.org' }, source: 'default', fileSet: false },
    systemMail: {
      value: { address: '', name: '', mailbox: '', smtp: { host: 'smtp.example.org', port: 587, tls: 'starttls' }, username: '', passwordSet: false, invitations: { address: '', mailbox: '', username: '', passwordSet: false } },
      source: 'default',
      fileSet: false,
    },
    adminHosts: { value: { hosts: [] }, source: 'default', fileSet: false },
    externalAccounts: externalAccounts(),
    access: access(),
    humanCheck: { value: { siteKey: '', secretSet: false }, source: 'default', fileSet: false },
    versionCheck: { value: { enabled: true }, source: 'default', fileSet: false },
    dns: { value: dns, source: dns.provider === '' ? 'default' : 'dashboard', fileSet: false },
  }
}

function summary(rest: Partial<DnsSummary> = {}): DnsSummary {
  return {
    provider: '',
    zones: [
      { zone: 'example.net', records: 10, inPlace: 10 },
      { zone: 'example.org', records: 10, inPlace: 9 },
    ],
    certificates: { count: 0, nextExpiry: null },
    ...rest,
  }
}

const WORKS: DnsCheck = { zones: [{ zone: 'example.org', domains: ['example.org'] }], missing: ['example.net'], canWrite: true, warnings: ['more_zones'] }

// Menus and dialogs animate in; jsdom never ends the animation's pointer-events: none.
const setup = () => userEvent.setup({ pointerEventsCheck: 0 })

function stored(dns: DnsSetting) {
  vi.mocked(getSettings).mockResolvedValue(settings(dns))
  vi.mocked(getDnsSummary).mockResolvedValue(summary(dns.provider === '' ? {} : { provider: dns.provider, certificates: { count: 2, nextExpiry: '2027-02-01T12:00:00Z' } }))
}

beforeEach(() => {
  vi.clearAllMocks()
  localStorage.clear()
  vi.mocked(listDomains).mockResolvedValue([domain('example.org'), domain('example.net')])
  vi.mocked(listCertificates).mockResolvedValue([])
  vi.mocked(putSetting).mockImplementation(async (_key, value) => ({ value, source: 'dashboard', fileSet: false }) as never)
  vi.mocked(resetSetting).mockResolvedValue(undefined)
  stored(MANUAL)
})

async function renderDns() {
  renderPage(<DnsSettingsSection />, '/dns')
  const heading = await screen.findByRole('heading', { level: 1, name: 'DNS provider' })
  await screen.findByRole('button', { name: 'Download zone file for example.org' })
  return heading.closest('header') as HTMLElement
}

function fact(name: string) {
  return within(screen.getByRole('list', { name: 'DNS status' })).getByRole('link', { name: new RegExp(`^${name}`) })
}

function zoneRow(zone: string) {
  return screen.getByRole('button', { name: `Download zone file for ${zone}` }).closest('li') as HTMLElement
}

async function openDialog(user: ReturnType<typeof setup>, button: string) {
  await user.click(await screen.findByRole('button', { name: button }))
  return screen.findByRole('dialog', { name: button })
}

async function pickProvider(user: ReturnType<typeof setup>, dialog: HTMLElement, name: string) {
  await user.click(within(dialog).getByRole('combobox', { name: /Provider/ }))
  await user.click(await screen.findByRole('option', { name }))
}

describe('DNS: Manual', () => {
  it('says Manual, sums the records in place, and has no certificates without a provider', async () => {
    const header = await renderDns()
    expect(within(header).getByText('Manual')).toBeInTheDocument()
    expect(within(header).getByRole('button', { name: 'Connect a provider' })).toBeEnabled()
    // One record short: the sum is a warning.
    expect(within(fact('Records in place')).getByText('19 of 20')).toHaveAttribute('data-slot', 'status-badge')
    expect(fact('Zones')).toHaveTextContent('2')
    expect(fact('Zones')).not.toHaveTextContent('through')
    expect(fact('Certificates')).toHaveTextContent('—')
    expect(fact('Certificates')).toHaveTextContent('Needs a DNS provider')
  })

  it('lists each zone as Manual, linked to its domain, with its zone file', async () => {
    const user = setup()
    await renderDns()
    const row = zoneRow('example.org')
    expect(within(row).getByText('Manual')).toBeInTheDocument()
    expect(within(row).getByText('9 of 10 in place')).toHaveAttribute('data-slot', 'status-badge')
    expect(within(zoneRow('example.net')).getByText('10 of 10 in place')).not.toHaveAttribute('data-slot', 'status-badge')
    expect(within(row).getByRole('link', { name: 'example.org' })).toHaveAttribute('href', '/domains/example.org/dns')
    await user.click(within(row).getByRole('button', { name: 'Download zone file for example.org' }))
    expect(downloadAuthorizedFile).toHaveBeenCalledWith(expect.stringMatching(/\/dns\/zones\/example\.org\/file$/), 'example.org.zone')
  })

  it('offers Disconnect disabled, with the reason', async () => {
    const user = setup()
    await renderDns()
    await user.click(screen.getByRole('button', { name: 'Actions for DNS' }))
    const item = await screen.findByRole('menuitem', { name: /Disconnect…/ })
    expect(item).toHaveAttribute('aria-disabled', 'true')
    expect(within(item).getByText('Nothing connected')).toBeInTheDocument()
  })

  it('shows the certificate field unavailable, with the reason', async () => {
    renderPage(<CertificatesSection />, '/certificates')
    const field = await screen.findByRole('combobox', { name: 'Order a certificate' })
    expect(field).toHaveAttribute('aria-disabled', 'true')
    expect(field).toHaveAccessibleDescription('Needs a DNS provider')
  })
})

describe('DNS: connected', () => {
  beforeEach(() => stored(CLOUDFLARE))

  it('names the provider, the zones through it, the next expiry, and which zone it reaches', async () => {
    const header = await renderDns()
    expect(within(header).getByText('Cloudflare')).toBeInTheDocument()
    expect(within(header).getByRole('button', { name: 'Change provider' })).toBeInTheDocument()
    expect(fact('Zones')).toHaveTextContent('1 through Cloudflare')
    expect(fact('Certificates')).toHaveTextContent('2')
    expect(fact('Certificates')).toHaveTextContent(`Next expires ${formatDay('2027-02-01T12:00:00Z')}`)
    expect(within(zoneRow('example.org')).getByText('Cloudflare')).toBeInTheDocument()
    expect(within(zoneRow('example.net')).getByText('Manual')).toBeInTheDocument()
  })

  it('offers to order a certificate', async () => {
    renderPage(<CertificatesSection />, '/certificates')
    expect(await screen.findByRole('combobox', { name: 'Order a certificate' })).not.toHaveAttribute('aria-disabled', 'true')
  })

  it('disconnects once confirmed, then loads again', async () => {
    const user = setup()
    await renderDns()
    await user.click(screen.getByRole('button', { name: 'Actions for DNS' }))
    await user.click(await screen.findByRole('menuitem', { name: 'Disconnect…' }))
    const dialog = await screen.findByRole('alertdialog', { name: 'Disconnect Cloudflare?' })
    expect(resetSetting).not.toHaveBeenCalled()
    await user.click(within(dialog).getByRole('button', { name: 'Disconnect' }))
    await waitFor(() => expect(resetSetting).toHaveBeenCalledWith('dns'))
    await waitFor(() => expect(getSettings).toHaveBeenCalledTimes(2))
    expect(getDnsSummary).toHaveBeenCalledTimes(2)
  })
})

describe('DNS: the connect dialog', () => {
  it('connects only after a check, which sends the provider, fields and token', async () => {
    const user = setup()
    await renderDns()
    const dialog = await openDialog(user, 'Connect a provider')
    const connect = within(dialog).getByRole('button', { name: 'Connect' })
    expect(connect).toHaveAttribute('aria-disabled', 'true')
    expect(connect).toHaveAccessibleDescription('Check first')

    vi.mocked(checkDns).mockResolvedValue(WORKS)
    await user.type(within(dialog).getByLabelText('API token'), 'cf-token')
    await user.click(within(dialog).getByRole('button', { name: 'Check' }))
    expect(checkDns).toHaveBeenCalledWith({ provider: 'cloudflare', fields: {}, token: 'cf-token' })
    const result = within(dialog).getByRole('status')
    for (const line of ['Token works', 'Reaches example.org', 'No zone for example.net · stays manual', 'Can write records', 'The token also reaches zones without a domain here.']) {
      expect(await within(result).findByText(line)).toBeInTheDocument()
    }
    // Unwrapped from its reason, the button is a new element.
    const ready = within(dialog).getByRole('button', { name: 'Connect' })
    expect(ready).not.toHaveAttribute('aria-disabled')

    await user.click(ready)
    await waitFor(() => expect(putSetting).toHaveBeenCalledWith('dns', { provider: 'cloudflare', fields: {}, token: 'cf-token' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(getSettings).toHaveBeenCalledTimes(2)
    expect(getDnsSummary).toHaveBeenCalledTimes(2)
  })

  it('drops the result once anything is edited', async () => {
    const user = setup()
    vi.mocked(checkDns).mockResolvedValue(WORKS)
    await renderDns()
    const dialog = await openDialog(user, 'Connect a provider')
    await user.type(within(dialog).getByLabelText('API token'), 'cf-token')
    await user.click(within(dialog).getByRole('button', { name: 'Check' }))
    expect(await within(dialog).findByText('Token works')).toBeInTheDocument()
    await user.type(within(dialog).getByLabelText('API token'), 'x')
    expect(within(dialog).queryByText('Token works')).not.toBeInTheDocument()
    const connect = within(dialog).getByRole('button', { name: 'Connect' })
    expect(connect).toHaveAttribute('aria-disabled', 'true')
    expect(connect).toHaveAccessibleDescription('Check first')
  })

  it('keeps Connect unavailable when the token can’t write records', async () => {
    const user = setup()
    vi.mocked(checkDns).mockResolvedValue({ ...WORKS, canWrite: false, writeProblem: 'permission denied' })
    await renderDns()
    const dialog = await openDialog(user, 'Connect a provider')
    await user.type(within(dialog).getByLabelText('API token'), 'cf-token')
    await user.click(within(dialog).getByRole('button', { name: 'Check' }))
    expect(await within(dialog).findByText("Can't write records: permission denied")).toBeInTheDocument()
    const connect = within(dialog).getByRole('button', { name: 'Connect' })
    expect(connect).toHaveAttribute('aria-disabled', 'true')
    expect(connect).toHaveAccessibleDescription("Can't write records")
  })

  it('says a refused token as a result line and keeps the focus on Check', async () => {
    const user = setup()
    vi.mocked(checkDns).mockRejectedValue(new ApiError({ status: 422, code: 'dns_token_failed', message: 'token refused', problem: 'token' }))
    await renderDns()
    const dialog = await openDialog(user, 'Connect a provider')
    await user.type(within(dialog).getByLabelText('API token'), 'bad-token')
    const check = within(dialog).getByRole('button', { name: 'Check' })
    await user.click(check)
    expect(await within(within(dialog).getByRole('status')).findByText('The provider refused the token.')).toBeInTheDocument()
    const connect = within(dialog).getByRole('button', { name: 'Connect' })
    expect(connect).toHaveAttribute('aria-disabled', 'true')
    expect(connect).toHaveAccessibleDescription('The provider refused the token.')
    expect(check).toHaveFocus()
  })

  it('marks and focuses the field a check refuses', async () => {
    const user = setup()
    vi.mocked(checkDns).mockRejectedValue(new ApiError({ status: 400, code: 'invalid_request', message: 'Access key ID is required', field: 'fields.accessKeyId' }))
    await renderDns()
    const dialog = await openDialog(user, 'Connect a provider')
    await pickProvider(user, dialog, 'Amazon Route 53')
    await user.type(within(dialog).getByLabelText('Secret access key'), 'secret')
    await user.click(within(dialog).getByRole('button', { name: 'Check' }))
    const input = within(dialog).getByLabelText('Access key ID')
    await waitFor(() => expect(input).toHaveFocus())
    expect(input).toHaveAttribute('aria-invalid', 'true')
    expect(input).toHaveAccessibleDescription('Access key ID is required')
    expect(checkDns).toHaveBeenCalledWith({ provider: 'route53', fields: { accessKeyId: '', region: 'us-east-1' }, token: 'secret' })
  })

  it('offers to switch to another provider', async () => {
    const user = setup()
    stored(CLOUDFLARE)
    vi.mocked(checkDns).mockResolvedValue(WORKS)
    await renderDns()
    const dialog = await openDialog(user, 'Change provider')
    await pickProvider(user, dialog, 'Hetzner Cloud')
    await user.type(within(dialog).getByLabelText('API token'), 'hz-token')
    await user.click(within(dialog).getByRole('button', { name: 'Check' }))
    await within(dialog).findByText('Token works')
    await user.click(within(dialog).getByRole('button', { name: 'Switch to Hetzner Cloud' }))
    await waitFor(() => expect(putSetting).toHaveBeenCalledWith('dns', { provider: 'hetzner', fields: {}, token: 'hz-token' }))
  })

  it('keeps the stored token for the same provider: sends none, and saves', async () => {
    const user = setup()
    stored(CLOUDFLARE)
    vi.mocked(checkDns).mockResolvedValue(WORKS)
    await renderDns()
    const dialog = await openDialog(user, 'Change provider')
    expect(within(dialog).getByLabelText('API token')).toHaveAccessibleDescription('Token set')
    await user.click(within(dialog).getByRole('button', { name: 'Check' }))
    expect(checkDns).toHaveBeenCalledWith({ provider: 'cloudflare', fields: {} })
    await within(dialog).findByText('Token works')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(putSetting).toHaveBeenCalledWith('dns', { provider: 'cloudflare', fields: {} }))
  })
})

describe('DNS: each provider’s fields', () => {
  it('folds Route 53’s Region under More options, us-east-1 to start', async () => {
    const user = setup()
    await renderDns()
    const dialog = await openDialog(user, 'Connect a provider')
    await pickProvider(user, dialog, 'Amazon Route 53')
    expect(within(dialog).getByLabelText('Access key ID')).toBeInTheDocument()
    expect(within(dialog).getByLabelText('Secret access key')).toBeInTheDocument()
    expect(within(dialog).queryByLabelText('Region')).not.toBeInTheDocument()
    await user.click(within(dialog).getByRole('button', { name: 'More options' }))
    expect(await within(dialog).findByLabelText('Region')).toHaveValue('us-east-1')
  })

  it('folds the RFC 2136 key algorithm under More options, hmac-sha256 to start', async () => {
    const user = setup()
    await renderDns()
    const dialog = await openDialog(user, 'Connect a provider')
    await pickProvider(user, dialog, 'Other DNS providers (RFC 2136)')
    expect(within(dialog).getByLabelText('Server')).toBeInTheDocument()
    expect(within(dialog).getByLabelText('Key name')).toBeInTheDocument()
    expect(within(dialog).getByLabelText('TSIG key')).toBeInTheDocument()
    expect(within(dialog).queryByRole('combobox', { name: /Key algorithm/ })).not.toBeInTheDocument()
    await user.click(within(dialog).getByRole('button', { name: 'More options' }))
    expect(await within(dialog).findByRole('combobox', { name: /Key algorithm/ })).toHaveTextContent('hmac-sha256')
  })
})
