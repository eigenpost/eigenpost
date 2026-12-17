/**
 * The admin app's pages, in the sidebars that show them: the server's (Overview first, at `/`), a domain's
 * (under `/domains/:domain/`, its Overview first) and a brand's (under `/brands/:id/`). Pages that belong
 * together sit under one collapse button of their own. The top bar's trail is worked out here too.
 */
import type { ComponentType } from 'react'
import {
  ActivityIcon,
  AtSignIcon,
  BanIcon,
  BotIcon,
  BookUserIcon,
  CircleDotIcon,
  ClipboardListIcon,
  FileBadgeIcon,
  FingerprintIcon,
  GlobeIcon,
  HandIcon,
  ImportIcon,
  InboxIcon,
  KeyRoundIcon,
  KeySquareIcon,
  LanguagesIcon,
  LayoutDashboardIcon,
  ListChecksIcon,
  MailCheckIcon,
  MailIcon,
  MailOpenIcon,
  MailPlusIcon,
  MailsIcon,
  MonitorIcon,
  NetworkIcon,
  PlugIcon,
  PaletteIcon,
  PauseIcon,
  RefreshCwIcon,
  ScrollTextIcon,
  SendHorizontalIcon,
  ServerIcon,
  SettingsIcon,
  ShieldCheckIcon,
  ShieldIcon,
  ShieldUserIcon,
  SmartphoneIcon,
  SquareAsteriskIcon,
  UserCheckIcon,
  UserPlusIcon,
  UsersIcon,
  type LucideIcon,
} from 'lucide-react'
import type { TranslationKey } from '@/i18n'
import { ActivitySection } from '@/sections/activity-section'
import { AliasesSection, CatchAllSection, ExtraAddressesSection } from '@/sections/addresses-section'
import { BrandsSection } from '@/sections/brands-section'
import type { BrandPage } from '@/brand-pages'
import { DeliverabilitySection, DomainReportsSection } from '@/sections/deliverability-section'
import { DomainHealthSection, DomainsSection, MailAppsSection } from '@/sections/domains-section'
import { DkimSection } from '@/sections/dkim-section'
import { DomainAddAccountsSection, DomainBlockedSection, DomainTwoFactorSection, SignInAtSection } from '@/sections/domain-access-section'
import { DomainDnsSection } from '@/sections/domain-dns'
import { DomainBrandSection, DomainMailServerSection, DomainWebAddressSection } from '@/sections/domain-look'
import { DomainOverviewSection } from '@/sections/domain-overview'
import { ImportSection } from '@/sections/import-section'
import { KeysSection } from '@/sections/keys-section'
import { AllInvitationsSection, InvitationsSection, MailboxesSection } from '@/sections/mailboxes-section'
import { DeliveryLogSection, HoldRulesSection, QueueSection } from '@/sections/outgoing-section'
import { OverviewSection } from '@/sections/overview-section'
import { AdministratorsSection, UsersSection } from '@/sections/users-section'
import { AddAccountsSection, HumanCheckSection, SignInRulesSection } from '@/sections/access-section'
import { BlocklistSection } from '@/sections/blocklist-section'
import { SignInsSection } from '@/sections/sign-ins-section'
import { SignInProvidersSection } from '@/sections/sign-in-providers-section'
import { SystemAddressesSection } from '@/sections/system-addresses-section'
import { SystemEmailsSection } from '@/sections/system-emails-section'
import { AdminAddressesSection, AssistantsSettingsSection, MailServersSection, UpdatesSection, WebAddressSection } from '@/sections/settings-section'
import { CertificatesSection, DnsSettingsSection } from '@/sections/settings-dns'

export interface Section {
  /** Relative to its sidebar's base; `''` is the base itself (an Overview). */
  path: string
  label: TranslationKey
  icon: LucideIcon
  Component: ComponentType
  /** Manages the mail server Eigenpost runs, so it is unavailable where Eigenpost doesn't run one. */
  bundledOnly?: boolean
}

/** Pages under one full sidebar button of their own, which opens to show them. */
export interface SectionFold {
  label: TranslationKey
  icon: LucideIcon
  sections: readonly Section[]
}

export type MenuItem = Section | SectionFold

export const isFold = (item: MenuItem): item is SectionFold => 'sections' in item

const flatten = (menu: readonly MenuItem[]): Section[] => menu.flatMap((item) => (isFold(item) ? item.sections : [item]))

/**
 * The server's sidebar. A page's address names the page, not its fold, so regrouping never moves an
 * address.
 */
export const SERVER_MENU: readonly MenuItem[] = [
  { path: '', label: 'admin.section.overview', icon: LayoutDashboardIcon, Component: OverviewSection },
  {
    label: 'admin.menu.directory',
    icon: BookUserIcon,
    sections: [
      { path: 'domains', label: 'admin.section.domains', icon: GlobeIcon, Component: DomainsSection },
      { path: 'brands', label: 'admin.section.brands', icon: PaletteIcon, Component: BrandsSection },
      { path: 'people', label: 'admin.page.everyone', icon: UsersIcon, Component: UsersSection },
      { path: 'people/administrators', label: 'admin.page.administrators', icon: ShieldUserIcon, Component: AdministratorsSection },
      { path: 'people/invitations', label: 'admin.page.invitations', icon: MailPlusIcon, Component: AllInvitationsSection, bundledOnly: true },
    ],
  },
  {
    label: 'admin.menu.queue',
    icon: SendHorizontalIcon,
    sections: [
      { path: 'queue', label: 'admin.page.messages', icon: MailsIcon, Component: QueueSection, bundledOnly: true },
      { path: 'hold-rules', label: 'admin.outgoing.holdRules', icon: PauseIcon, Component: HoldRulesSection, bundledOnly: true },
    ],
  },
  {
    label: 'admin.menu.observability',
    icon: ActivityIcon,
    sections: [
      { path: 'activity', label: 'admin.section.activity', icon: ActivityIcon, Component: ActivitySection },
      { path: 'sign-in-log', label: 'admin.page.signInLog', icon: ScrollTextIcon, Component: SignInsSection, bundledOnly: true },
      { path: 'delivery-log', label: 'admin.page.deliveryLog', icon: ClipboardListIcon, Component: DeliveryLogSection, bundledOnly: true },
      { path: 'deliverability', label: 'admin.section.deliverability', icon: MailCheckIcon, Component: DeliverabilitySection, bundledOnly: true },
    ],
  },
  {
    label: 'admin.menu.security',
    icon: ShieldIcon,
    sections: [
      { path: 'sign-in-rules', label: 'admin.page.signInRules', icon: KeyRoundIcon, Component: SignInRulesSection },
      { path: 'add-accounts', label: 'admin.page.addAccounts', icon: UserPlusIcon, Component: AddAccountsSection },
      { path: 'blocked', label: 'admin.page.blocked', icon: BanIcon, Component: BlocklistSection },
      { path: 'human-check', label: 'admin.humanCheck.title', icon: HandIcon, Component: HumanCheckSection },
      { path: 'keys', label: 'admin.page.encryptionKeys', icon: KeySquareIcon, Component: KeysSection },
      { path: 'certificates', label: 'admin.certificates.title', icon: FileBadgeIcon, Component: CertificatesSection, bundledOnly: true },
    ],
  },
  {
    label: 'admin.menu.integrations',
    icon: PlugIcon,
    sections: [
      { path: 'sign-in-providers', label: 'admin.section.signInProviders', icon: FingerprintIcon, Component: SignInProvidersSection },
      { path: 'dns', label: 'admin.page.dnsProvider', icon: NetworkIcon, Component: DnsSettingsSection, bundledOnly: true },
      { path: 'assistants', label: 'admin.settings.assistants.title', icon: BotIcon, Component: AssistantsSettingsSection },
    ],
  },
  {
    label: 'admin.menu.settings',
    icon: SettingsIcon,
    sections: [
      { path: 'web-address', label: 'admin.page.webAddress', icon: MonitorIcon, Component: WebAddressSection },
      { path: 'mail-servers', label: 'admin.settings.mailServers.title', icon: ServerIcon, Component: MailServersSection },
      { path: 'system-mail', label: 'admin.page.systemMail', icon: MailIcon, Component: SystemEmailsSection },
      { path: 'admin-addresses', label: 'admin.page.adminAddresses', icon: ShieldCheckIcon, Component: AdminAddressesSection },
      { path: 'updates', label: 'admin.settings.versionCheck.title', icon: RefreshCwIcon, Component: UpdatesSection },
    ],
  },
]

export const SECTIONS: readonly Section[] = flatten(SERVER_MENU)

/**
 * Where each page that moved now lives: old address (no leading slash) → new one. The one table of
 * moves; the router turns each into a redirect that keeps the query and the `#` part.
 */
export const MOVED_PAGES: Readonly<Record<string, string>> = {
  users: '/people',
  access: '/sign-in-rules',
  blocklist: '/blocked',
  'sign-ins': '/sign-in-log',
  outgoing: '/queue',
  webmail: '/web-address',
  'system-emails': '/system-mail',
  'admin-app': '/admin-addresses',
  'settings/access': '/sign-in-rules',
  'settings/blocklist': '/blocked',
  'settings/sign-in-providers': '/sign-in-providers',
  'settings/assistants': '/assistants',
  'settings/mail': '/web-address',
  'settings/system-emails': '/system-mail',
  'settings/dns': '/dns',
  'settings/admin-app': '/admin-addresses',
  'settings/keys': '/keys',
}

/**
 * Parts of an old page that became pages of their own, by the old address and its `#` part: the redirect goes
 * to the part's page instead of the old page's first.
 */
export const MOVED_PARTS: Readonly<Record<string, string>> = {
  'settings/access#human-check': '/human-check',
  'settings/dns#certificates': '/certificates',
  'outgoing#outgoing-hold-rules': '/hold-rules',
  'outgoing#outgoing-history': '/delivery-log',
}

/** Where an old address goes: its part's own page, else the page's; the query kept, and the `#` part unless it named a part. */
export function movedTarget(from: string, to: string, search: string, hash: string): string {
  const part = MOVED_PARTS[`${from}${hash}`]
  return part !== undefined ? `${part}${search}` : `${to}${search}${hash}`
}

/** A domain's sidebar, its pages under `/domains/:domain/`. */
export const DOMAIN_MENU: readonly MenuItem[] = [
  { path: '', label: 'admin.section.overview', icon: LayoutDashboardIcon, Component: DomainOverviewSection },
  {
    label: 'admin.menu.directory',
    icon: BookUserIcon,
    sections: [
      { path: 'mailboxes', label: 'admin.section.mailboxes', icon: InboxIcon, Component: MailboxesSection, bundledOnly: true },
      { path: 'aliases', label: 'admin.aliases.title', icon: UsersIcon, Component: AliasesSection, bundledOnly: true },
      { path: 'extra-addresses', label: 'admin.extra.title', icon: AtSignIcon, Component: ExtraAddressesSection, bundledOnly: true },
      { path: 'catch-all', label: 'admin.page.catchAll', icon: SquareAsteriskIcon, Component: CatchAllSection, bundledOnly: true },
      { path: 'invitations', label: 'admin.page.invitations', icon: MailPlusIcon, Component: InvitationsSection, bundledOnly: true },
      { path: 'people', label: 'admin.page.people', icon: UserCheckIcon, Component: UsersSection },
      { path: 'import', label: 'admin.section.import', icon: ImportIcon, Component: ImportSection, bundledOnly: true },
    ],
  },
  { path: 'queue', label: 'admin.menu.queue', icon: SendHorizontalIcon, Component: QueueSection, bundledOnly: true },
  {
    label: 'admin.menu.observability',
    icon: ActivityIcon,
    sections: [
      { path: 'sign-in-log', label: 'admin.page.signInLog', icon: ScrollTextIcon, Component: SignInsSection, bundledOnly: true },
      { path: 'delivery-log', label: 'admin.page.deliveryLog', icon: ClipboardListIcon, Component: DeliveryLogSection, bundledOnly: true },
      { path: 'reports', label: 'admin.page.reports', icon: MailOpenIcon, Component: DomainReportsSection, bundledOnly: true },
      { path: 'health', label: 'admin.page.healthChecks', icon: ListChecksIcon, Component: DomainHealthSection, bundledOnly: true },
    ],
  },
  {
    label: 'admin.menu.security',
    icon: ShieldIcon,
    sections: [
      { path: 'sign-in-at', label: 'admin.page.signInAt', icon: MonitorIcon, Component: SignInAtSection },
      { path: 'add-accounts', label: 'admin.page.accountsTheyCanAdd', icon: UserPlusIcon, Component: DomainAddAccountsSection },
      { path: 'blocked', label: 'admin.page.blocked', icon: BanIcon, Component: DomainBlockedSection },
      { path: 'two-factor', label: 'admin.page.twoFactor', icon: SmartphoneIcon, Component: DomainTwoFactorSection, bundledOnly: true },
    ],
  },
  {
    label: 'admin.menu.dns',
    icon: NetworkIcon,
    sections: [
      { path: 'dns', label: 'admin.page.records', icon: NetworkIcon, Component: DomainDnsSection, bundledOnly: true },
      { path: 'signing-keys', label: 'admin.section.dkim', icon: KeyRoundIcon, Component: DkimSection, bundledOnly: true },
      { path: 'mail-apps', label: 'admin.domains.clientSettings', icon: SmartphoneIcon, Component: MailAppsSection, bundledOnly: true },
    ],
  },
  {
    label: 'admin.menu.settings',
    icon: SettingsIcon,
    sections: [
      { path: 'brand', label: 'admin.page.brand', icon: PaletteIcon, Component: DomainBrandSection },
      { path: 'web-address', label: 'admin.page.webAddress', icon: MonitorIcon, Component: DomainWebAddressSection },
      { path: 'mail-server', label: 'admin.page.mailServer', icon: ServerIcon, Component: DomainMailServerSection },
      { path: 'system-addresses', label: 'admin.systemAddresses.title', icon: MailsIcon, Component: SystemAddressesSection, bundledOnly: true },
    ],
  },
]

export const DOMAIN_PAGES: readonly Section[] = flatten(DOMAIN_MENU)

/** A domain's pages that moved, relative to the domain: old → new. */
export const MOVED_DOMAIN_PAGES: Readonly<Record<string, string>> = {
  addresses: 'aliases',
  checks: 'health',
  access: 'sign-in-at',
}

/** A brand's sidebar, its pages under `/brands/:id/`; the brand editor shows the part each names. */
export const BRAND_MENU: ReadonlyArray<{ path: BrandPage; label: TranslationKey; icon: LucideIcon }> = [
  { path: '', label: 'admin.section.overview', icon: LayoutDashboardIcon },
  { path: 'logo', label: 'admin.page.logoAndIcons', icon: CircleDotIcon },
  { path: 'colours', label: 'admin.brands.colours', icon: PaletteIcon },
  { path: 'emails', label: 'admin.page.emails', icon: MailIcon },
  { path: 'used-by', label: 'admin.page.usedBy', icon: GlobeIcon },
  { path: 'language', label: 'admin.page.language', icon: LanguagesIcon },
]

function partsOf(pathname: string): string[] {
  return pathname.replace(/^\/+|\/+$/g, '').split('/').map(decodeURIComponent)
}

/**
 * The domain open at `pathname` and which of its pages shows (`''` for its Overview), or null outside
 * `/domains/:domain/`.
 */
export function domainAt(pathname: string): { domain: string; page: string } | null {
  const parts = partsOf(pathname)
  if (parts[0] !== 'domains' || !parts[1]) return null
  const page = DOMAIN_PAGES.find((item) => item.path === parts[2])?.path ?? ''
  return { domain: parts[1].toLowerCase(), page }
}

/** The brand open at `pathname` and which of its pages shows, or null outside `/brands/:id/` (a new brand included). */
export function brandAt(pathname: string): { id: string; page: BrandPage } | null {
  const parts = partsOf(pathname)
  if (parts[0] !== 'brands' || !parts[1] || parts[1] === 'new') return null
  return { id: parts[1], page: BRAND_MENU.find((item) => item.path === parts[2])?.path ?? '' }
}

/** The server page showing at `pathname` (a domain's or brand's pages count as its list), or undefined for none. */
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
 * The trail for the page at `pathname`: the page alone, or Domains › example.org › Aliases for a
 * domain's page, and › the address on a mailbox's own page; Brands › its name › its page for a brand.
 * `tail` is a name only the page knows.
 */
export function trailAt(pathname: string, tail: string | null): Crumb[] {
  const parts = partsOf(pathname)
  const last = (crumbs: Crumb[]) => crumbs.map((crumb, index) => (index === crumbs.length - 1 ? { label: crumb.label } : crumb))
  if (parts[0] === 'domains' && parts.length >= 2 && parts[1] !== '') {
    const domain = parts[1]!
    const base = `/domains/${encodeURIComponent(domain)}`
    const page = DOMAIN_PAGES.find((item) => item.path !== '' && item.path === parts[2])
    const crumbs: Crumb[] = [{ label: 'admin.section.domains', to: '/domains' }, { label: { text: domain }, to: base }]
    if (page === undefined) return last(crumbs)
    const mailbox = page.path === 'mailboxes' && parts[3] ? parts[3] : null
    if (mailbox !== null) return [...crumbs, { label: page.label, to: `${base}/${page.path}` }, { label: { text: mailbox } }]
    return [...crumbs, { label: page.label }]
  }
  if (parts[0] === 'brands' && parts.length >= 2) {
    const name: Crumb['label'] = tail !== null ? { text: tail } : parts[1] === 'new' ? 'admin.brands.new' : 'admin.section.brands'
    const crumbs: Crumb[] = [{ label: 'admin.section.brands', to: '/brands' }, { label: name, to: `/brands/${encodeURIComponent(parts[1]!)}` }]
    const page = BRAND_MENU.find((item) => item.path !== '' && item.path === parts[2])
    return page === undefined ? last(crumbs) : [...crumbs, { label: page.label }]
  }
  const section = sectionAt(pathname)
  return section === undefined ? [] : [{ label: section.label }]
}
