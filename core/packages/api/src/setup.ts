// Setting up an install from the browser before its first administrator exists
// (docs/api/setup-and-settings.md), which only the installer's pages do. These routes need no session; all
// but the first two need the setup cookie `POST setup/code` sets.
import type { DnsFields, DnsProvider, InstallAddresses, InstallAnswers, InstallProgress, SetupPurpose, SetupResult, SetupServerRequest, SetupServerResult, SetupState } from './types'
import { DEFAULT_BASE_URL, send, throwApiError } from './core'

const SETUP = '/api/v1/setup'

async function post(path: string, body: unknown, baseUrl: string): Promise<Response> {
  const response = await send(`${baseUrl}${SETUP}${path}`, {
    method: 'POST',
    credentials: 'include',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  })
  if (!response.ok) {
    await throwApiError(response)
  }
  return response
}

async function get<T>(path: string, baseUrl: string): Promise<T> {
  const response = await send(`${baseUrl}${SETUP}${path}`, { method: 'GET', credentials: 'include' })
  if (!response.ok) {
    await throwApiError(response)
  }
  return (await response.json()) as T
}

/** GET /api/v1/setup: whether setup is needed, the screen it stopped at, and whether a bundled server is here. */
export function getSetup(baseUrl: string = DEFAULT_BASE_URL): Promise<SetupState> {
  return get<SetupState>('', baseUrl)
}

/** POST /api/v1/setup/code: `403 setup_code_invalid` for a wrong code; sets the setup cookie. */
export async function enterSetupCode(code: string, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  await post('/code', { code }, baseUrl)
}

/** POST /api/v1/setup/server: `422 mail_server_unreachable` names `which` didn't answer. */
export async function setupServer(request: SetupServerRequest, baseUrl: string = DEFAULT_BASE_URL): Promise<SetupServerResult> {
  const response = await post('/server', request, baseUrl)
  return (await response.json()) as SetupServerResult
}

/** POST /api/v1/setup/administrator: makes the first administrator; they sign in to the admin app themselves. */
export async function setupAdministrator(address: string, password: string, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  await post('/administrator', { address, password }, baseUrl)
}

/** POST /api/v1/setup/purpose: sets who may sign in and ends setup; the code stops working. */
export async function setupPurpose(purpose: SetupPurpose, baseUrl: string = DEFAULT_BASE_URL): Promise<SetupResult> {
  const response = await post('/purpose', { purpose }, baseUrl)
  return (await response.json()) as SetupResult
}

// Before anything is installed, at the server's own address.

/** POST /api/v1/setup/answers: `400 invalid_request` names the field refused. */
export async function setInstallAnswers(answers: InstallAnswers, baseUrl: string = DEFAULT_BASE_URL): Promise<void> {
  await post('/answers', answers, baseUrl)
}

/** GET /api/v1/setup/addresses */
export function getInstallAddresses(baseUrl: string = DEFAULT_BASE_URL): Promise<InstallAddresses> {
  return get<InstallAddresses>('/addresses', baseUrl)
}

/** POST /api/v1/setup/addresses: sets the records at a DNS provider, which the install then keeps;
 * `replace` changes ones with another address too. `422 dns_token_failed` when it can't. */
export async function publishInstallAddresses(
  request: { provider: DnsProvider; fields: DnsFields; token: string; replace: boolean },
  baseUrl: string = DEFAULT_BASE_URL,
): Promise<InstallAddresses> {
  const response = await post('/addresses', request, baseUrl)
  return (await response.json()) as InstallAddresses
}

/** POST /api/v1/setup/install: `409 not_ready` until every name leads to the server. */
export async function startInstall(baseUrl: string = DEFAULT_BASE_URL): Promise<InstallProgress> {
  const response = await post('/install', {}, baseUrl)
  return (await response.json()) as InstallProgress
}

/** GET /api/v1/setup/install */
export function getInstall(baseUrl: string = DEFAULT_BASE_URL): Promise<InstallProgress> {
  return get<InstallProgress>('/install', baseUrl)
}
