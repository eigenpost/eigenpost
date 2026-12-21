/** A server's host, port and security: their usual ports, names and how one is written out. */
import type { MailServer, MailServerPart, ServerEndpoint, ServerSecurity } from '@eigenpost/api/types'
import { useT, type TranslationKey } from '@eigenpost/i18n'

export const USUAL_PORTS: Record<MailServerPart, Record<ServerSecurity, number>> = {
  imap: { tls: 993, starttls: 143, none: 143 },
  smtp: { tls: 465, starttls: 587, none: 25 },
  sieve: { tls: 4190, starttls: 4190, none: 4190 },
}

export const PART_NAME: Record<MailServerPart, TranslationKey> = {
  imap: 'auth.server.imap',
  smtp: 'auth.server.smtp',
  sieve: 'auth.server.sieve',
}

export function emptyEndpoint(part: MailServerPart): ServerEndpoint {
  return { host: '', port: USUAL_PORTS[part].tls, tls: 'tls' }
}

export function emptyServer(): MailServer {
  return { imap: emptyEndpoint('imap'), smtp: emptyEndpoint('smtp'), sieve: null }
}

export function useSecurityLabel(): (security: ServerSecurity) => string {
  const t = useT()
  return (security) =>
    security === 'tls' ? t('auth.server.tls') : security === 'starttls' ? t('auth.server.starttls') : t('auth.server.plain')
}

/** Every field filled in: a host and a port in range. */
export function endpointComplete(endpoint: ServerEndpoint): boolean {
  return endpoint.host.trim() !== '' && endpointPortValid(endpoint)
}

export function endpointPortValid(endpoint: ServerEndpoint): boolean {
  return Number.isInteger(endpoint.port) && endpoint.port > 0 && endpoint.port < 65536
}
