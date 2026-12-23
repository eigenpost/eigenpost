/**
 * Setup in the browser, every screen: the code (from the link without showing it, or typed), the mail
 * server (bundled, found by domain, or by its addresses, the unreachable one named and focused), the
 * first administrator, what the server is for, then Ready, which opens the admin app once it answers.
 */
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  ApiError,
  enterSetupCode,
  getInstall,
  getInstallAddresses,
  getSetup,
  publishInstallAddresses,
  setInstallAnswers,
  setupAdministrator,
  setupSignIn,
  setupServer,
  startInstall,
} from '@eigenpost/api'
import type { DnsRecord, InstallProgress, SetupState } from '@eigenpost/api/types'
import { App } from '@/App'

vi.mock('@eigenpost/api', async (original) => ({
  ...(await original<typeof import('@eigenpost/api')>()),
  getSetup: vi.fn(),
  enterSetupCode: vi.fn(),
  setupServer: vi.fn(),
  setupAdministrator: vi.fn(),
  setupSignIn: vi.fn(),
  setInstallAnswers: vi.fn(),
  getInstallAddresses: vi.fn(),
  publishInstallAddresses: vi.fn(),
  startInstall: vi.fn(),
  getInstall: vi.fn(),
}))

const CODE = 'ABCD-EFGH-JKLM-NPQR-STUV-WXYZ'
const gone = () => new ApiError({ status: 404, code: 'not_found', message: 'not found' })

/** Setup stands at `step`; once a call moves it on, at each of `later`. */
function setupAt(step: SetupState['step'], later: SetupState['step'][] = [], rest: Partial<SetupState> = {}) {
  const at = (next: SetupState['step']): SetupState => ({ needed: next !== 'done', step: next, bundled: true, passwordMinLength: null, domain: null, ...rest })
  const mock = vi.mocked(getSetup).mockReset()
  for (const next of [step, ...later]) mock.mockResolvedValueOnce(at(next))
  mock.mockRejectedValue(gone())
}

function open(path: string) {
  window.history.replaceState(null, '', path)
  return render(<App />)
}

const setup = () => userEvent.setup()

beforeEach(() => {
  vi.clearAllMocks()
  for (const call of [enterSetupCode, setupAdministrator, setInstallAnswers]) vi.mocked(call).mockResolvedValue(undefined)
})

afterEach(() => {
  vi.useRealTimers()
})

describe('Setup: the code', () => {
  it('asks for the code and nothing else, saying where it is', async () => {
    setupAt('code')
    open('/users')
    expect(await screen.findByRole('heading', { level: 1 })).toHaveTextContent('Set up')
    const field = screen.getByLabelText('Setup code')
    expect(field).toHaveAccessibleDescription("In the install's output or the server log")
    expect(screen.queryByRole('list', { name: 'Setup steps' })).not.toBeInTheDocument()
  })

  it('enters the code from the setup link without showing it, and takes it out of the address', async () => {
    setupAt('code', ['server'], { bundled: false })
    open(`/?code=${CODE}`)
    expect(await screen.findByRole('heading', { level: 1, name: 'Mail server' })).toBeInTheDocument()
    expect(enterSetupCode).toHaveBeenCalledTimes(1)
    expect(enterSetupCode).toHaveBeenCalledWith(CODE)
    expect(screen.queryByLabelText('Setup code')).not.toBeInTheDocument()
    await waitFor(() => expect(window.location.search.includes('code')).toBe(false))
  })

  it('shows the code screen only when the link’s code is wrong, saying so', async () => {
    setupAt('code')
    vi.mocked(enterSetupCode).mockRejectedValue(new ApiError({ status: 403, code: 'setup_code_invalid', message: 'invalid' }))
    open(`/?code=${CODE.toLowerCase().replaceAll('-', '')}`)
    expect(await screen.findByRole('alert')).toHaveTextContent('Wrong setup code.')
    expect(screen.getByLabelText('Setup code')).toHaveValue(CODE)
  })

  it('takes the code typed in any case, with or without dashes, and shows it in groups', async () => {
    const user = setup()
    setupAt('code', ['server'], { bundled: false })
    open('/')
    const field = await screen.findByLabelText('Setup code')
    await user.type(field, 'abcd efgh-jklmnpqr stuvwxyz')
    expect(field).toHaveValue(CODE)
    await user.click(screen.getByRole('button', { name: 'Continue' }))
    await waitFor(() => expect(enterSetupCode).toHaveBeenCalledWith(CODE))
    expect(await screen.findByRole('heading', { level: 1, name: 'Mail server' })).toBeInTheDocument()
  })

  it('refuses a short code without asking, focus on the field', async () => {
    const user = setup()
    setupAt('code')
    open('/')
    const field = await screen.findByLabelText('Setup code')
    await user.type(field, 'ABCD-EFGH')
    await user.click(screen.getByRole('button', { name: 'Continue' }))
    expect(screen.getByRole('alert')).toHaveTextContent('The code has 24 letters and digits.')
    expect(field).toHaveFocus()
    expect(enterSetupCode).not.toHaveBeenCalled()
  })

  it('says a wrong code is wrong, focus back on the field', async () => {
    const user = setup()
    setupAt('code')
    vi.mocked(enterSetupCode).mockRejectedValue(new ApiError({ status: 403, code: 'setup_code_invalid', message: 'invalid' }))
    open('/')
    await user.type(await screen.findByLabelText('Setup code'), CODE)
    await user.click(screen.getByRole('button', { name: 'Continue' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('Wrong setup code.')
    expect(screen.getByLabelText('Setup code')).toHaveFocus()
  })

  it('goes to the admin app when someone else finished setup first', async () => {
    setupAt('code')
    vi.mocked(enterSetupCode).mockRejectedValue(new ApiError({ status: 409, code: 'setup_done', message: 'done' }))
    open(`/?code=${CODE}`)
    expect(await screen.findByRole('heading', { level: 1, name: 'Ready' })).toBeInTheDocument()
    expect(await screen.findByRole('button', { name: 'Open admin app' })).toBeEnabled()
  })
})

describe('Setup: the mail server', () => {
  it('takes the bundled server without asking, one step fewer', async () => {
    setupAt('server', ['administrator'])
    vi.mocked(setupServer).mockResolvedValue({ imap: { host: 'mail.example.org', port: 993, tls: 'tls' }, smtp: { host: 'mail.example.org', port: 465, tls: 'tls' }, sieve: null })
    open('/')
    expect(await screen.findByRole('heading', { level: 1, name: 'First administrator' })).toBeInTheDocument()
    expect(setupServer).toHaveBeenCalledWith({ kind: 'bundled' })
    expect(screen.getByText('Step 1 of 2')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Back' })).not.toBeInTheDocument()
  })

  it('shows the bundled server that does not answer, to try again', async () => {
    const user = setup()
    setupAt('server', ['administrator'])
    vi.mocked(setupServer).mockRejectedValueOnce(new ApiError({ status: 422, code: 'mail_server_unreachable', message: 'no', which: 'imap' }))
    open('/')
    expect(await screen.findByText('Mail server on this machine')).toBeInTheDocument()
    vi.mocked(setupServer).mockResolvedValue({ imap: { host: 'mail.example.org', port: 993, tls: 'tls' }, smtp: { host: 'mail.example.org', port: 465, tls: 'tls' }, sieve: null })
    await user.click(screen.getByRole('button', { name: 'Continue' }))
    expect(await screen.findByRole('heading', { level: 1, name: 'First administrator' })).toBeInTheDocument()
  })

  it('finds an existing server by its domain, showing what was reached before going on', async () => {
    const user = setup()
    setupAt('server', ['administrator'], { bundled: false })
    vi.mocked(setupServer).mockResolvedValue({
      imap: { host: 'imap.example.net', port: 993, tls: 'tls' },
      smtp: { host: 'smtp.example.net', port: 587, tls: 'starttls' },
      sieve: null,
    })
    open('/')
    await user.type(await screen.findByLabelText('Mail domain'), 'Example.net')
    await user.click(screen.getByRole('button', { name: 'Find' }))
    await waitFor(() => expect(setupServer).toHaveBeenCalledWith({ kind: 'existing', domain: 'example.net' }))
    const reached = await screen.findByRole('list', { name: 'Reached' })
    expect(reached).toHaveTextContent('imap.example.net:993')
    expect(reached).toHaveTextContent('smtp.example.net:587· STARTTLS')
    await user.click(screen.getByRole('button', { name: 'Continue' }))
    expect(await screen.findByRole('heading', { level: 1, name: 'Sign in as administrator' })).toBeInTheDocument()
  })

  it('names the server that can’t be reached and puts focus on the field to fix', async () => {
    const user = setup()
    setupAt('server', [], { bundled: false })
    vi.mocked(setupServer).mockRejectedValue(new ApiError({ status: 422, code: 'mail_server_unreachable', message: 'unreachable', which: 'imap' }))
    open('/')
    const domain = await screen.findByLabelText('Mail domain')
    await user.type(domain, 'example.net')
    await user.click(screen.getByRole('button', { name: 'Find' }))
    expect(await screen.findByText("The IMAP server can't be reached.")).toBeInTheDocument()
    expect(domain).toHaveFocus()
    expect(domain).toHaveAttribute('aria-invalid', 'true')
    expect(domain).toHaveAccessibleDescription("The IMAP server can't be reached.")
  })

  it('by its addresses, marks the unreachable server’s fields and focuses its host', async () => {
    const user = setup()
    setupAt('server', [], { bundled: false })
    vi.mocked(setupServer).mockRejectedValue(new ApiError({ status: 422, code: 'mail_server_unreachable', message: 'unreachable', which: 'smtp' }))
    open('/')
    await user.click(await screen.findByRole('radio', { name: 'Server addresses' }))
    const imap = screen.getByRole('group', { name: 'IMAP' })
    const smtp = screen.getByRole('group', { name: 'SMTP' })
    await user.type(within(imap).getByLabelText('Host'), 'imap.example.net')
    await user.type(within(smtp).getByLabelText('Host'), 'smtp.example.net')
    await user.click(screen.getByRole('button', { name: 'Test' }))
    await waitFor(() =>
      expect(setupServer).toHaveBeenCalledWith({
        kind: 'existing',
        imap: { host: 'imap.example.net', port: 993, tls: 'tls' },
        smtp: { host: 'smtp.example.net', port: 465, tls: 'tls' },
      }),
    )
    const smtpHost = within(smtp).getByLabelText('Host')
    await waitFor(() => expect(smtpHost).toHaveFocus())
    expect(smtpHost).toHaveAttribute('aria-invalid', 'true')
    expect(smtpHost).toHaveAccessibleDescription("The SMTP server can't be reached.")
    expect(within(imap).getByLabelText('Host')).not.toHaveAttribute('aria-invalid')
  })

  it('says when no server is found for a domain', async () => {
    const user = setup()
    setupAt('server', [], { bundled: false })
    vi.mocked(setupServer).mockRejectedValue(new ApiError({ status: 404, code: 'not_found', message: 'not found' }))
    open('/')
    await user.type(await screen.findByLabelText('Mail domain'), 'example.net')
    await user.click(screen.getByRole('button', { name: 'Find' }))
    expect(await screen.findByText('No mail server found')).toBeInTheDocument()
    expect(screen.getByRole('heading', { level: 1 })).toHaveTextContent('Mail server')
  })

  it('asks for the code again when it has run out', async () => {
    const user = setup()
    setupAt('server')
    vi.mocked(setupServer).mockRejectedValue(new ApiError({ status: 403, code: 'setup_code_invalid', message: 'invalid' }))
    open('/')
    await user.click(await screen.findByRole('button', { name: 'Continue' }))
    expect(await screen.findByText('Enter the setup code again.')).toBeInTheDocument()
    expect(screen.getByLabelText('Setup code')).toBeInTheDocument()
  })
})

describe('Setup: the first administrator', () => {
  it('says the shortest password the server takes, and catches a shorter one before sending, focus on it', async () => {
    const user = setup()
    setupAt('administrator', [], { passwordMinLength: 10 })
    open('/')
    await user.type(await screen.findByLabelText('Address'), 'alice@example.org')
    const password = screen.getByLabelText(/^Password/)
    expect(password).toHaveAccessibleName('Passwordat least 10 characters')
    await user.type(password, 'short')
    await user.click(screen.getByRole('button', { name: 'Create administrator' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('Use at least 10 characters.')
    expect(password).toHaveFocus()
    expect(setupAdministrator).not.toHaveBeenCalled()
  })

  it('creates the administrator on the bundled server, on to who can sign in', async () => {
    const user = setup()
    setupAt('administrator', ['signin'], { passwordMinLength: 8 })
    open('/')
    await user.type(await screen.findByLabelText('Address'), 'Alice@Example.org')
    await user.type(screen.getByLabelText(/^Password/), 'correct horse')
    await user.type(screen.getByLabelText('Repeat password'), 'correct horse')
    await user.click(screen.getByRole('button', { name: 'Create administrator' }))
    await waitFor(() => expect(setupAdministrator).toHaveBeenCalledWith('alice@example.org', 'correct horse'))
    expect(await screen.findByRole('heading', { level: 1, name: 'Sign-in' })).toHaveFocus()
    // Nothing chosen yet starts on the narrower answer.
    expect(screen.getByRole('radio', { name: /People on your domains/ })).toBeChecked()
  })

  it('shows what is wrong with the address at the address', async () => {
    const user = setup()
    setupAt('administrator')
    const message = "The mail server doesn't have exmaple.org. It has example.org."
    vi.mocked(setupAdministrator).mockRejectedValue(new ApiError({ status: 400, code: 'invalid_request', message, field: 'address' }))
    open('/')
    const address = await screen.findByLabelText('Address')
    await user.type(address, 'alice@exmaple.org')
    await user.type(screen.getByLabelText(/^Password/), 'correct horse')
    await user.type(screen.getByLabelText('Repeat password'), 'correct horse')
    await user.click(screen.getByRole('button', { name: 'Create administrator' }))
    await waitFor(() => expect(address).toHaveFocus())
    expect(address).toHaveAccessibleDescription(message)
  })

  it('catches passwords that differ, focus on the repeat', async () => {
    const user = setup()
    setupAt('administrator')
    open('/')
    await user.type(await screen.findByLabelText('Address'), 'alice@example.org')
    await user.type(screen.getByLabelText(/^Password/), 'correct horse')
    await user.type(screen.getByLabelText('Repeat password'), 'correct hose')
    await user.click(screen.getByRole('button', { name: 'Create administrator' }))
    expect(screen.getByLabelText('Repeat password')).toHaveFocus()
    expect(setupAdministrator).not.toHaveBeenCalled()
  })
})

describe('Setup: who can sign in', () => {
  const result = { admin: 'https://admin.example.org', webmail: 'https://mail.example.org' }

  it('ends setup, and opens the admin app once it answers', async () => {
    const user = setup()
    setupAt('signin')
    vi.mocked(setupSignIn).mockResolvedValue(result)
    open('/')
    await user.click(await screen.findByRole('button', { name: 'Continue' }))
    expect(setupSignIn).toHaveBeenCalledWith('domains')
    vi.mocked(getSetup).mockRejectedValueOnce(new TypeError('Failed to fetch'))
    expect(await screen.findByRole('heading', { level: 1, name: 'Ready' })).toBeInTheDocument()
    expect(screen.getByText('https://admin.example.org')).toBeInTheDocument()
    expect(screen.getByText('https://mail.example.org')).toBeInTheDocument()
    expect(await screen.findByRole('button', { name: 'Open admin app' })).toBeEnabled()
  })

  it('waits for the admin app while nothing answers here', async () => {
    const user = setup()
    setupAt('signin')
    vi.mocked(setupSignIn).mockImplementation(async () => {
      vi.mocked(getSetup).mockRejectedValue(new ApiError({ status: 502, code: undefined, message: 'Bad Gateway' }))
      return result
    })
    open('/')
    await user.click(await screen.findByRole('button', { name: 'Continue' }))
    expect(await screen.findByRole('button', { name: 'Starting…' })).toBeDisabled()
    vi.mocked(getSetup).mockRejectedValue(gone())
    expect(await screen.findByRole('button', { name: 'Open admin app' })).toBeEnabled()
  })

  it('names the administrator’s domain before someone else’s mail server, or lets anyone sign in', async () => {
    const user = setup()
    setupAt('signin', [], { bundled: false, domain: 'example.org' })
    vi.mocked(setupSignIn).mockResolvedValue(result)
    open('/')
    expect(await screen.findByRole('radio', { name: /People at example\.org/ })).toBeChecked()
    await user.click(screen.getByRole('radio', { name: /Anyone with a mail account/ }))
    await user.click(screen.getByRole('button', { name: 'Continue' }))
    await waitFor(() => expect(setupSignIn).toHaveBeenCalledWith('anyone'))
  })
})

describe('Setup: a link with answers', () => {
  it('asks only for the password, and ends setup with who can sign in as told', async () => {
    const user = setup()
    setupAt('administrator', ['signin'], { passwordMinLength: 8 })
    vi.mocked(setupSignIn).mockResolvedValue({ admin: 'https://admin.example.org', webmail: null })
    open('/?admin=alice%40example.org&signin=anyone')
    expect(await screen.findByLabelText('Address')).toHaveValue('alice@example.org')
    expect(window.location.search).toBe('')
    expect(screen.getByLabelText(/^Password/)).toHaveFocus()
    await user.type(screen.getByLabelText(/^Password/), 'correct horse')
    await user.type(screen.getByLabelText('Repeat password'), 'correct horse')
    await user.click(screen.getByRole('button', { name: 'Create administrator' }))
    expect(await screen.findByRole('heading', { level: 1, name: 'Ready' })).toBeInTheDocument()
    expect(setupSignIn).toHaveBeenCalledWith('anyone')
  })
})

describe('Setup before anything is installed', () => {
  const before = { answers: null, private: false, portsTaken: false }
  const answers = { kind: 'mail', domain: 'example.org', mailHost: 'mail.example.org', adminHost: 'admin.example.org' } as const
  const record = (name: string, state: DnsRecord['state'], found: string[] = []): DnsRecord => ({ name, type: 'A', value: '192.0.2.10', state, found })

  it('asks what to run and its names, the usual ones following the domain until changed', async () => {
    const user = setup()
    setupAt('choose', ['addresses'], { bundled: false, before })
    vi.mocked(getInstallAddresses).mockResolvedValue({ records: [record('mail.example.org', 'missing')], ready: false })
    open('/')
    expect(await screen.findByRole('radio', { name: 'Full mail server' })).toBeChecked()
    await user.click(screen.getByRole('button', { name: 'Continue' }))
    expect(screen.getByText('Step 2 of 4')).toBeInTheDocument()
    await user.type(screen.getByLabelText('Mail domain'), 'Example.org')
    expect(screen.getByLabelText('Mail server host name')).toHaveValue('mail.example.org')
    const admin = screen.getByLabelText('Admin app host name')
    await user.clear(admin)
    await user.type(admin, 'mail.example.org')
    await user.click(screen.getByRole('button', { name: 'Continue' }))
    expect(admin).toHaveFocus()
    expect(admin).toHaveAccessibleDescription('The admin app needs a name of its own.')
    expect(setInstallAnswers).not.toHaveBeenCalled()
    await user.clear(admin)
    await user.type(admin, 'manage.example.org')
    await user.click(screen.getByRole('button', { name: 'Continue' }))
    expect(setInstallAnswers).toHaveBeenCalledWith({ kind: 'mail', domain: 'example.org', mailHost: 'mail.example.org', adminHost: 'manage.example.org' })
    expect(await screen.findByRole('heading', { level: 1, name: 'Addresses' })).toBeInTheDocument()
  })

  it('offers no mail server where another web server has its ports', async () => {
    setupAt('choose', [], { bundled: false, before: { ...before, portsTaken: true } })
    open('/')
    expect(await screen.findByRole('radio', { name: 'Full mail server' })).toBeDisabled()
    expect(screen.getByRole('radio', { name: 'Webmail only' })).toBeChecked()
    expect(screen.getByText('Another web server uses port 80 or 443 here.')).toBeInTheDocument()
  })

  it('installs only once the names lead here, setting them at a provider and replacing only when told', async () => {
    const user = setup()
    setupAt('addresses', ['install'], { bundled: false, before: { ...before, answers } })
    const wrong = { records: [record('mail.example.org', 'published'), record('admin.example.org', 'wrong', ['198.51.100.7'])], ready: false }
    vi.mocked(getInstallAddresses).mockResolvedValue(wrong)
    vi.mocked(publishInstallAddresses).mockResolvedValue(wrong)
    vi.mocked(startInstall).mockResolvedValue({ operation: null, next: 'https://admin.example.org/setup?code=x', forwards: [] })
    vi.mocked(getInstall).mockResolvedValue({ operation: { state: 'running', step: 'Images', error: '' }, next: 'https://admin.example.org/setup?code=x', forwards: [] })
    open('/')
    expect(await screen.findByText('Now 198.51.100.7')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Install' })).toBeDisabled()
    await user.click(screen.getByRole('radio', { name: 'DNS provider' }))
    await user.type(screen.getByLabelText('API token'), 'token')
    await user.click(screen.getByRole('button', { name: 'Set records' }))
    expect(publishInstallAddresses).toHaveBeenLastCalledWith({ provider: 'cloudflare', fields: {}, token: 'token', replace: false })
    vi.mocked(publishInstallAddresses).mockResolvedValue({ records: [record('admin.example.org', 'published')], ready: true })
    await user.click(await screen.findByRole('button', { name: 'Replace records' }))
    expect(publishInstallAddresses).toHaveBeenLastCalledWith({ provider: 'cloudflare', fields: {}, token: 'token', replace: true })
    expect(await screen.findByText('The names lead here.')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Install' }))
    expect(await screen.findByRole('heading', { level: 1, name: 'Install' })).toBeInTheDocument()
  })

  it('says why an install failed and tries again, then waits for the admin address when this page’s server is gone', async () => {
    const user = setup()
    setupAt('install', [], { bundled: false, before: { ...before, answers } })
    const at = (state: 'running' | 'failed', step: string, error = ''): InstallProgress => ({ operation: { state, step, error }, next: 'https://admin.example.org/setup?code=x', forwards: [] })
    vi.mocked(getInstall).mockResolvedValue(at('failed', 'Images', 'could not download'))
    vi.mocked(startInstall).mockResolvedValue(at('running', ''))
    open('/')
    expect(await screen.findByRole('alert')).toHaveTextContent('could not download')
    vi.mocked(getInstall).mockRejectedValue(new TypeError('Failed to fetch'))
    await user.click(screen.getByRole('button', { name: 'Retry' }))
    expect(await screen.findByText('Setup goes on at admin.example.org.')).toBeInTheDocument()
  })
})
