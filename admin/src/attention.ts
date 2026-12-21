/**
 * What needs attention, as the Overview and a domain's Overview list it: each item's severity, its line and
 * the page it is fixed on.
 */
import type { AdminDomain, AdminUser, AttentionItem } from '@eigenpost/api/types'
import { domainPath } from '@/domains-state'
import type { Translate } from '@/i18n'

/** `notice` is neutral: something to know, nothing wrong. */
type Severity = 'problem' | 'warning' | 'notice'

/** Where the upgrade is explained, for a new version. */
const UPGRADE_GUIDE = 'https://github.com/eigenpost/eigenpost/blob/main/docs/hosting/upgrading.md'

/** One row of Needs attention: how bad, what, and where it's fixed (`null`: nowhere to send it). */
export interface Concern {
  key: string
  severity: Severity
  text: string
  to: string | null
  /** The domain a row is about, so the domain list doesn't say it again. */
  domain: string | null
  checkedAt: string | null
  /** Pages elsewhere, opened in a new tab. */
  links?: Array<{ href: string; label: string }>
}

const PROBLEM_KINDS = new Set(['domain_not_ready', 'blocklisted', 'queue_failing'])
const DOMAIN_KINDS = new Set(['domain_not_ready', 'domain_unchecked'])

/** The page an item is fixed on, and its line. An unknown kind says so in words and links nowhere. */
function describe(item: AttentionItem, t: Translate): { to: string | null; text: string } {
  const target = item.target ?? ''
  const domainPage = domainPath(target, 'health')
  switch (item.kind) {
    case 'domain_not_ready':
      return {
        to: domainPage,
        text: item.count ? t('admin.attention.domainFailing', { domain: target, count: item.count }) : t('admin.attention.domainNotReady', { domain: target }),
      }
    case 'domain_unchecked':
      return {
        to: target ? domainPage : '/domains',
        text: target ? t('admin.attention.domainUnchecked', { domain: target }) : t('admin.attention.domainsUnchecked'),
      }
    case 'queue_failing':
      return { to: '/queue', text: t('admin.attention.queueFailing', { count: item.count ?? 0 }) }
    case 'blocklisted':
      return { to: '/deliverability', text: t('admin.attention.blocklisted', { list: target }) }
    case 'sign_in_failures':
      return { to: '/sign-in-log?show=failed', text: t('admin.attention.signInFailures', { count: item.count ?? 0 }) }
    case 'new_version':
      return { to: null, text: t('admin.attention.newVersion', { version: target }) }
    default:
      return { to: null, text: target ? t('admin.attention.unknownTarget', { target }) : t('admin.attention.unknown') }
  }
}

/**
 * Everything that needs attention, problems first. A domain the server is checking now isn't said to be
 * unchecked: the domain list says it is checking.
 */
export function concerns(items: AttentionItem[], unprotected: AdminUser[], domains: AdminDomain[] | null, t: Translate): Concern[] {
  const byName = new Map((domains ?? []).map((domain) => [domain.domain, domain]))
  const rows: Concern[] = []
  items.forEach((item, index) => {
    const domain = DOMAIN_KINDS.has(item.kind) && item.target ? item.target : null
    const known = domain === null ? undefined : byName.get(domain)
    if (item.kind === 'domain_unchecked' && known?.checking === true) return
    rows.push({
      key: `${item.kind}-${item.target ?? index}`,
      severity: PROBLEM_KINDS.has(item.kind) ? 'problem' : item.kind === 'new_version' ? 'notice' : 'warning',
      ...describe(item, t),
      domain,
      checkedAt: known?.checkedAt ?? null,
      links:
        item.kind === 'new_version' && item.url !== undefined
          ? [
              { href: item.url, label: t('admin.attention.releaseNotes') },
              { href: UPGRADE_GUIDE, label: t('admin.attention.upgradeGuide') },
            ]
          : undefined,
    })
  })
  for (const user of unprotected) {
    rows.push({
      key: `two-factor-${user.id}`,
      severity: 'warning',
      text: t('admin.attention.noTwoFactor', { address: user.address }),
      // The Users page takes a search from the address, which narrows the list to this person.
      to: `/people/administrators?q=${encodeURIComponent(user.address)}`,
      domain: null,
      checkedAt: null,
    })
  }
  // Stable, so the server's order holds within each severity.
  return (['problem', 'warning', 'notice'] as const).flatMap((severity) => rows.filter((row) => row.severity === severity))
}

