/**
 * Setup in the browser, every screen: the code (from the link without showing it, or typed), the mail
 * server (bundled, found by domain, or by its addresses, the unreachable one named and focused), the
 * first administrator, what the server is for, then Ready, which opens the admin app once it answers.
 */
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError, enterSetupCode, getSetup, setupAdministrator, setupPurpose, setupServer } from '@eigenpost/api'
import type { SetupState } from '@eigenpost/api/types'
import { App } from '@/App'

vi.mock('@eigenpost/api', async (original) => ({
  ...(await original<typeof import('@eigenpost/api')>()),
  getSetup: vi.fn(),
  enterSetupCode: vi.fn(),
  setupServer: vi.fn(),
  setupAdministrator: vi.fn(),
  setupPurpose: vi.fn(),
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
  for (const call of [enterSetupCode, setupAdministrator]) vi.mocked(call).mockResolvedValue(undefined)
})

afterEach(() => {
  vi.useRealTimers()
})

describe('Setup: the code', () => {
  it('asks for the code and nothing else, saying where it is, every step ahead shown not done', async () => {
    setupAt('code')
    open('/users')
    expect(await screen.findByRole('heading', { level: 1 })).toHaveTextContent('Set up')
    const field = screen.getByLabelText('Setup code')
    expect(field).toHaveAccessibleDescription("In the install's output or the server log")
    const steps = within(screen.getByRole('list', { name: 'Setup steps' })).getAllByRole('listitem')
    expect(steps).toHaveLength(3)
    for (const step of steps) {
      expect(step).not.toHaveAttribute('aria-current')
      expect(step.textContent).not.toMatch(/done/)
    }
  })

  it('enters the code from the setup link without showing it, and takes it out of the address', async () => {
    setupAt('code', ['server'])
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
    setupAt('code', ['server'])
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
  it('takes the bundled server with one click', async () => {
    const user = setup()
    setupAt('server', ['administrator'])
    vi.mocked(setupServer).mockResolvedValue({ imap: { host: 'mail.example.org', port: 993, tls: 'tls' }, smtp: { host: 'mail.example.org', port: 465, tls: 'tls' }, sieve: null })
    open('/')
    expect(await screen.findByText('Mail server on this machine')).toBeInTheDocument()
    expect(screen.getByText('Found')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Continue' }))
    await waitFor(() => expect(setupServer).toHaveBeenCalledWith({ kind: 'bundled' }))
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

  it('creates the administrator on the bundled server, on to what the server is for', async () => {
    const user = setup()
    setupAt('administrator', ['signin'], { passwordMinLength: 8 })
    open('/')
    await user.type(await screen.findByLabelText('Address'), 'Alice@Example.org')
    await user.type(screen.getByLabelText(/^Password/), 'correct horse')
    await user.type(screen.getByLabelText('Repeat password'), 'correct horse')
    await user.click(screen.getByRole('button', { name: 'Create administrator' }))
    await waitFor(() => expect(setupAdministrator).toHaveBeenCalledWith('alice@example.org', 'correct horse'))
    expect(await screen.findByRole('heading', { level: 1, name: 'Purpose' })).toHaveFocus()
    // Nothing chosen yet starts on the narrower answer.
    expect(screen.getByRole('radio', { name: /Mail for your organization/ })).toBeChecked()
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

describe('Setup: what the server is for', () => {
  const result = { admin: 'https://admin.example.org', webmail: 'https://mail.example.org' }

  it('ends setup, and opens the admin app once it answers', async () => {
    const user = setup()
    setupAt('signin')
    vi.mocked(setupPurpose).mockResolvedValue(result)
    open('/')
    await user.click(await screen.findByRole('button', { name: 'Continue' }))
    expect(setupPurpose).toHaveBeenCalledWith('own')
    vi.mocked(getSetup).mockRejectedValueOnce(new TypeError('Failed to fetch'))
    expect(await screen.findByRole('heading', { level: 1, name: 'Ready' })).toBeInTheDocument()
    expect(screen.getByText('https://admin.example.org')).toBeInTheDocument()
    expect(screen.getByText('https://mail.example.org')).toBeInTheDocument()
    for (const step of within(screen.getByRole('list', { name: 'Setup steps' })).getAllByRole('listitem')) {
      expect(step.textContent).toMatch(/, done$/)
    }
    expect(await screen.findByRole('button', { name: 'Open admin app' })).toBeEnabled()
  })

  it('waits for the admin app while nothing answers here', async () => {
    const user = setup()
    setupAt('signin')
    vi.mocked(setupPurpose).mockImplementation(async () => {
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
    vi.mocked(setupPurpose).mockResolvedValue(result)
    open('/')
    expect(await screen.findByRole('radio', { name: /Mail at example\.org/ })).toBeChecked()
    await user.click(screen.getByRole('radio', { name: /A webmail for any mail account/ }))
    await user.click(screen.getByRole('button', { name: 'Continue' }))
    await waitFor(() => expect(setupPurpose).toHaveBeenCalledWith('anyone'))
  })
})
