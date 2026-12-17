/**
 * The admin app's pages: the sidebar's, grouped as it shows them (Overview first, at `/`), and the
 * pages of one domain, under `/domains/:domain/`. The top bar's trail is worked out here too.
 */
import type { ComponentType } from 'react'
import { ActivityIcon, AtSignIcon, BanIcon, BotIcon, FingerprintIcon, GlobeIcon, ImportIcon, InboxIcon, KeyRoundIcon, KeySquareIcon, LayoutDashboardIcon, ListChecksIcon, LogInIcon, MailCheckIcon, MailIcon, MailsIcon, NetworkIcon, PaletteIcon, SendHorizontalIcon, SettingsIcon, ShieldCheckIcon, SlidersHorizontalIcon, UserCheckIcon, UsersIcon, type LucideIcon } from 'lucide-react'
import type { TranslationKey } from '@/i18n'
import { DOMAIN_HOME } from '@/domains-state'
import { ActivitySection } from '@/sections/activity-section'
import { AddressesSection } from '@/sections/addresses-section'
import { BrandsSection } from '@/sections/brands-section'
import { DeliverabilitySection } from '@/sections/deliverability-section'
import { DomainChecksSection, DomainsSection } from '@/sections/domains-section'
import { DkimSection } from '@/sections/dkim-section'
import { DomainAccessSection } from '@/sections/domain-access-section'
import { DomainDnsSection } from '@/sections/domain-dns'
import { ImportSection } from '@/sections/import-section'
import { KeysSection } from '@/sections/keys-section'
import { MailboxesSection } from '@/sections/mailboxes-section'
import { OutgoingSection } from '@/sections/outgoing-section'
import { OverviewSection } from '@/sections/overview-section'
import { UsersSection } from '@/sections/users-section'
import { AccessSection } from '@/sections/access-section'
import { BlocklistSection } from '@/sections/blocklist-section'
import { SignInsSection } from '@/sections/sign-ins-section'
import { SignInProvidersSection } from '@/sections/sign-in-providers-section'
import { SystemAddressesSection } from '@/sections/system-addresses-section'
import { SystemEmailsSection } from '@/sections/system-emails-section'
import { AdminAppSettingsSection, AssistantsSettingsSection, MailSettingsSection } from '@/sections/settings-section'
import { DnsSettingsSection } from '@/sections/settings-dns'

export interface Section {
  /** `''` is the index page. */
  path: string
  label: TranslationKey
  icon: LucideIcon
  Component: ComponentType
  /** Manages the mail server Eigenpost runs, so it is unavailable where Eigenpost doesn't run one. */
  bundledOnly?: boolean
}

/** Pages folded under one sidebar button of their own, which opens to show them. */
export interface SectionFold {
  label: TranslationKey
  icon: LucideIcon
  sections: readonly Section[]
}

export interface SectionGroup {
  /** `null` for the group that needs no heading (Overview). */
  label: TranslationKey | null
  items: readonly (Section | SectionFold)[]
}

/**
 * The server's sidebar, grouped by what an administrator comes to do; pages set once and seldom opened
 * again fold under a named button. A page's address names the page, not its group or fold, so regrouping
 * never moves an address.
 */
export const SECTION_GROUPS: readonly SectionGroup[] = [
  {
    label: null,
    items: [{ path: '', label: 'admin.section.overview', icon: LayoutDashboardIcon, Component: OverviewSection }],
  },
  {
    label: 'admin.group.people',
    items: [
      { path: 'users', label: 'admin.section.users', icon: UsersIcon, Component: UsersSection },
      { path: 'access', label: 'admin.section.access', icon: KeyRoundIcon, Component: AccessSection },
      { path: 'blocklist', label: 'admin.section.blocklist', icon: BanIcon, Component: BlocklistSection },
      { path: 'sign-ins', label: 'admin.section.signIns', icon: LogInIcon, Component: SignInsSection, bundledOnly: true },
    ],
  },
  {
    label: 'admin.group.mail',
    items: [
      { path: 'domains', label: 'admin.section.domains', icon: GlobeIcon, Component: DomainsSection, bundledOnly: true },
      { path: 'outgoing', label: 'admin.section.outgoing', icon: SendHorizontalIcon, Component: OutgoingSection, bundledOnly: true },
      { path: 'deliverability', label: 'admin.section.deliverability', icon: MailCheckIcon, Component: DeliverabilitySection, bundledOnly: true },
      {
        label: 'admin.nav.mailSettings',
        icon: SlidersHorizontalIcon,
        sections: [
          { path: 'webmail', label: 'admin.section.webmail', icon: MailIcon, Component: MailSettingsSection },
          { path: 'system-emails', label: 'admin.settings.systemEmails.title', icon: MailsIcon, Component: SystemEmailsSection },
        ],
      },
    ],
  },
  {
    label: 'admin.group.server',
    items: [
      { path: 'activity', label: 'admin.section.activity', icon: ActivityIcon, Component: ActivitySection },
      {
        label: 'admin.nav.serverSettings',
        icon: SettingsIcon,
        sections: [
          { path: 'admin-app', label: 'admin.settings.group.adminApp', icon: ShieldCheckIcon, Component: AdminAppSettingsSection },
          { path: 'keys', label: 'admin.keys.title', icon: KeySquareIcon, Component: KeysSection },
        ],
      },
    ],
  },
  {
    label: 'admin.group.appearance',
    items: [{ path: 'brands', label: 'admin.section.brands', icon: PaletteIcon, Component: BrandsSection }],
  },
  {
    label: 'admin.group.connections',
    items: [
      { path: 'sign-in-providers', label: 'admin.section.signInProviders', icon: FingerprintIcon, Component: SignInProvidersSection },
      { path: 'assistants', label: 'admin.settings.assistants.title', icon: BotIcon, Component: AssistantsSettingsSection },
      { path: 'dns', label: 'admin.dns.page', icon: NetworkIcon, Component: DnsSettingsSection, bundledOnly: true },
    ],
  },
]

export const isFold = (item: Section | SectionFold): item is SectionFold => 'sections' in item

export const SECTIONS: readonly Section[] = SECTION_GROUPS.flatMap((group) => group.items.flatMap((item) => (isFold(item) ? item.sections : [item])))

/**
 * Where each page that moved now lives: old address (no leading slash) → new one. The one table of
 * moves; the router turns each into a redirect that keeps the query and the `#` part.
 */
export const MOVED_PAGES: Readonly<Record<string, string>> = {
  'settings/access': '/access',
  'settings/blocklist': '/blocklist',
  'settings/sign-in-providers': '/sign-in-providers',
  'settings/assistants': '/assistants',
  'settings/mail': '/webmail',
  'settings/system-emails': '/system-emails',
  'settings/dns': '/dns',
  'settings/admin-app': '/admin-app',
  'settings/keys': '/keys',
}

/** The pages of one domain, under `/domains/:domain/`, in the order the domain's sidebar shows them. */
export const DOMAIN_PAGES: readonly Section[] = [
  { path: 'mailboxes', label: 'admin.section.mailboxes', icon: InboxIcon, Component: MailboxesSection, bundledOnly: true },
  { path: 'addresses', label: 'admin.section.addresses', icon: AtSignIcon, Component: AddressesSection, bundledOnly: true },
  { path: 'dns', label: 'admin.dns.page', icon: NetworkIcon, Component: DomainDnsSection, bundledOnly: true },
  { path: 'checks', label: 'admin.section.checks', icon: ListChecksIcon, Component: DomainChecksSection, bundledOnly: true },
  { path: 'access', label: 'admin.section.domainAccess', icon: UserCheckIcon, Component: DomainAccessSection, bundledOnly: true },
  { path: 'system-addresses', label: 'admin.systemAddresses.title', icon: MailsIcon, Component: SystemAddressesSection, bundledOnly: true },
  { path: 'signing-keys', label: 'admin.section.dkim', icon: KeyRoundIcon, Component: DkimSection, bundledOnly: true },
  { path: 'import', label: 'admin.section.import', icon: ImportIcon, Component: ImportSection, bundledOnly: true },
]

/**
 * The domain open at `pathname` and which of its pages shows (`''` for none of them), or null outside
 * `/domains/:domain/`.
 */
export function domainAt(pathname: string): { domain: string; page: string } | null {
  const parts = pathname.replace(/^\/+|\/+$/g, '').split('/').map(decodeURIComponent)
  if (parts[0] !== 'domains' || !parts[1]) return null
  const page = DOMAIN_PAGES.find((item) => item.path === parts[2])?.path ?? ''
  return { domain: parts[1].toLowerCase(), page }
}

/** The sidebar page showing at `pathname` (a domain's pages count as Domains), or undefined for none. */
export function sectionAt(pathname: string): Section | undefined {
  const path = pathname.replace(/^\/+|\/+$/g, '')
  const exact = SECTIONS.find((item) => item.path === path)
  if (exact !== undefined) return exact
  return SECTIONS.find((item) => item.path !== '' && path.startsWith(`${item.path}/`))
}

/** One part of the top bar's trail: a phrase or a name, and where it leads (none for the last). */
export interface Crumb {
  label: TranslationKey | { text: string }
  to?: string
}

/**
 * The trail for the page at `pathname`: the page alone, or Domains › example.org › Mailboxes for a
 * domain's page, and › the address on a mailbox's own page. `tail` is a name only the page knows.
 */
export function trailAt(pathname: string, tail: string | null): Crumb[] {
  const parts = pathname.replace(/^\/+|\/+$/g, '').split('/').map(decodeURIComponent)
  if (parts[0] === 'domains' && parts.length >= 2 && parts[1] !== '') {
    const domain = parts[1]!
    const base = `/domains/${encodeURIComponent(domain)}`
    const page = DOMAIN_PAGES.find((item) => item.path === parts[2])
    const crumbs: Crumb[] = [{ label: 'admin.section.domains', to: '/domains' }, { label: { text: domain }, to: `${base}/${DOMAIN_HOME}` }]
    if (page === undefined) return crumbs.map((crumb, index) => (index === crumbs.length - 1 ? { label: crumb.label } : crumb))
    const mailbox = page.path === 'mailboxes' && parts[3] ? parts[3] : null
    if (mailbox !== null) return [...crumbs, { label: page.label, to: `${base}/${page.path}` }, { label: { text: mailbox } }]
    return [...crumbs, { label: page.label }]
  }
  if (parts[0] === 'brands' && parts.length >= 2) {
    return [{ label: 'admin.section.brands', to: '/brands' }, { label: tail !== null ? { text: tail } : parts[1] === 'new' ? 'admin.brands.new' : 'admin.section.brands' }]
  }
  const section = sectionAt(pathname)
  return section === undefined ? [] : [{ label: section.label }]
}
