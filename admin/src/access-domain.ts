/**
 * A domain's own entry in the `access` setting: its web address, where its users sign in, what they can add and its
 * blocklist; read with the defaults an entry leaves out, and written back in its place.
 */
import type { AccessDomain, AccessSetting, DomainWebmailSource } from '@eigenpost/api/types'
import type { TranslationKey } from '@/i18n'

/** A webmail address as stored: `https://` and a host alone; null when what's typed isn't one. */
export function webmailAddress(typed: string): string | null {
  const text = typed.trim().toLowerCase()
  if (text === '') return null
  const full = text.includes('://') ? text : `https://${text}`
  if (!URL.canParse(full)) return null
  const url = new URL(full)
  if (url.protocol !== 'https:' || url.hostname === '' || url.pathname !== '/' || url.search !== '' || url.hash !== '') return null
  return url.origin
}

/** A domain's entry as stored, or an empty one. */
export function domainEntry(access: AccessSetting, domain: string): AccessDomain {
  const stored = (access.domains ?? []).find((entry) => entry.domain === domain)
  return { domain, signInAt: [], add: null, blocklist: [], webmail: null, signInOnlyThere: false, ...stored }
}

/**
 * The setting with the domain's entry replaced, in its place. With a mail server here an entry with nothing of its
 * own is left out, as if never set; without one the entry is the domain itself, so it always stays.
 */
export function withDomainEntry(access: AccessSetting, entry: AccessDomain, bundled: boolean): AccessSetting {
  const empty =
    entry.signInAt.length === 0 && entry.add === null && (entry.blocklist ?? []).length === 0 && (entry.webmail ?? null) === null && entry.signInOnlyThere !== true
  const domains = access.domains ?? []
  const at = domains.findIndex((item) => item.domain === entry.domain)
  const rest = domains.filter((item) => item.domain !== entry.domain)
  const next = empty && bundled ? rest : at === -1 ? [...domains, entry] : domains.map((item) => (item.domain === entry.domain ? entry : item))
  return { rules: access.rules, domains: next, blocklist: access.blocklist ?? [] }
}

/** Where a domain's web address in force comes from, in words. */
export const WEBMAIL_SOURCE: Record<DomainWebmailSource, TranslationKey> = {
  domain: 'admin.webAddress.own',
  file: 'admin.webAddress.operatorDefault',
  server: 'admin.page.serverDefaultShort',
}

