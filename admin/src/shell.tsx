/**
 * The admin app's frame, in the webmail's look: a sidebar with the server's pages in groups, or, while a
 * domain is open, that domain's own pages, collapsing to icons on a desktop and a sheet on a phone, ending
 * in the signed-in person's menu; beside it a top bar with the trail to the page (each part but the last
 * a link) and the command menu, then the open page.
 */
import { useEffect, useState, useSyncExternalStore } from 'react'
import { Link, NavLink, Outlet, useLocation, useNavigate } from 'react-router'
import {
  ArrowLeftIcon,
  CheckIcon,
  ChevronRightIcon,
  ChevronsUpDownIcon,
  GlobeIcon,
  LanguagesIcon,
  LogOutIcon,
  MonitorIcon,
  MoonIcon,
  ServerIcon,
  SunIcon,
} from 'lucide-react'
import { listAccounts, logout } from '@eigenpost/api'
import { AuthShell } from '@eigenpost/session/auth-shell'
import { brand, useBrand } from '@eigenpost/session/brand'
import { SidebarBrand } from '@eigenpost/session/brand-logo'
import { useSession } from '@eigenpost/session/use-session'
import { Avatar, AvatarFallback } from '@eigenpost/ui/components/avatar'
import { Button } from '@eigenpost/ui/components/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger,
} from '@eigenpost/ui/components/dropdown-menu'
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarGroup,
  SidebarGroupContent,
  SidebarGroupLabel,
  SidebarHeader,
  SidebarInset,
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarProvider,
  SidebarRail,
  SidebarTrigger,
  useSidebar,
} from '@eigenpost/ui/components/sidebar'
import { getLanguage, languages, setLanguage, subscribeLanguage, useT } from '@/i18n'
import { keepLanguage, setTheme, useTheme, type ThemeChoice } from '@/device-prefs'
import { DOMAIN_PAGES, SECTION_GROUPS, domainAt, isFold, sectionAt, trailAt, type Section, type SectionFold } from '@/section-list'
import { DomainsProvider } from '@/domains-provider'
import { useTrailTail } from '@/trail'
import { CommandMenu } from '@/command-menu'
import { AppInfoProvider } from '@/app-info'
import { useAppInfo, useBundled } from '@/app-info-state'
import { Unavailable } from '@eigenpost/ui/components/unavailable'
import { Popover, PopoverContent, PopoverTrigger } from '@eigenpost/ui/components/popover'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@eigenpost/ui/components/collapsible'
import { Command, CommandEmpty, CommandInput, CommandItem, CommandList } from '@eigenpost/ui/components/command'
import { DOMAIN_HOME, domainPath, useDomains } from '@/domains-state'
import { cn } from '@eigenpost/ui/lib/utils'

/** Ends the session here, even when the request fails: the screen must not stay signed in. */
function useSignOut(): { signOut: () => void; signingOut: boolean } {
  const { setUnauthenticated } = useSession()
  const [signingOut, setSigningOut] = useState(false)
  return {
    signingOut,
    signOut: () => {
      setSigningOut(true)
      logout()
        .catch((err: unknown) => console.warn('Sign-out request failed; signed out here', err))
        .finally(() => {
          setUnauthenticated()
          setSigningOut(false)
        })
    },
  }
}

/** The signed-in person's address: their primary account's. Null until known. */
function usePrimaryAddress(): string | null {
  const [address, setAddress] = useState<string | null>(null)
  useEffect(() => {
    let cancelled = false
    listAccounts()
      .then((accounts) => {
        const primary = accounts.find((account) => account.isPrimary) ?? accounts[0]
        if (!cancelled && primary) setAddress(primary.address ?? primary.imapUsername)
      })
      .catch((err: unknown) => console.warn('Could not load the signed-in address', err))
    return () => {
      cancelled = true
    }
  }, [])
  return address
}

/** A phone's menu closes once a section is picked. */
function CloseMenuOnNavigate() {
  const { pathname } = useLocation()
  const { setOpenMobile } = useSidebar()
  useEffect(() => setOpenMobile(false), [pathname, setOpenMobile])
  return null
}

/** A cosmetic name from the address's local part, as the webmail's menu shows it: "alice.smith" → "Alice Smith". */
function nameFromAddress(address: string): string {
  const words = (address.split('@')[0] ?? address).split(/[._-]+/).filter(Boolean)
  if (words.length === 0) return address
  return words.map((word) => word[0]!.toUpperCase() + word.slice(1)).join(' ')
}

function NavUser() {
  const t = useT()
  const { isMobile, state } = useSidebar()
  const { signOut, signingOut } = useSignOut()
  const address = usePrimaryAddress()
  const app = useAppInfo()
  const theme = useTheme()
  const language = useSyncExternalStore(subscribeLanguage, getLanguage)
  const name = address === null ? '' : nameFromAddress(address)
  const initial = name ? name[0]!.toUpperCase() : ''
  const iconOnly = state === 'collapsed' && !isMobile

  const themes: Array<{ value: ThemeChoice; label: string; Icon: typeof SunIcon }> = [
    { value: 'system', label: t('admin.theme.system'), Icon: MonitorIcon },
    { value: 'light', label: t('admin.theme.light'), Icon: SunIcon },
    { value: 'dark', label: t('admin.theme.dark'), Icon: MoonIcon },
  ]

  function chooseLanguage(code: string) {
    keepLanguage(code)
    setLanguage(code).catch((err: unknown) => console.error(`Couldn't load ${code}`, err))
  }

  return (
    <SidebarMenu>
      <SidebarMenuItem>
        <DropdownMenu>
          <DropdownMenuTrigger
            render={
              <SidebarMenuButton
                size="lg"
                aria-label={address ?? t('admin.account')}
                tooltip={{ children: address ?? t('admin.account'), hidden: !iconOnly }}
                className="data-popup-open:bg-sidebar-accent data-popup-open:text-sidebar-accent-foreground"
              />
            }
          >
            <Avatar className="size-8">
              <AvatarFallback>{initial}</AvatarFallback>
            </Avatar>
            <span className="grid min-w-0 flex-1 text-start leading-tight">
              <span className="truncate font-medium">{name}</span>
              <span className="truncate text-xs text-muted-foreground">{address}</span>
            </span>
            <ChevronsUpDownIcon className="ms-auto text-muted-foreground" />
          </DropdownMenuTrigger>
          <DropdownMenuContent className="w-64" side={isMobile ? 'top' : 'inline-end'} align="end" sideOffset={4}>
            <DropdownMenuGroup>
              <DropdownMenuLabel className="flex items-center gap-2 px-1.5 py-1.5 font-normal">
                <Avatar className="size-8">
                  <AvatarFallback>{initial}</AvatarFallback>
                </Avatar>
                <span className="grid min-w-0 flex-1 leading-tight">
                  <span className="truncate text-sm font-medium text-foreground">{name}</span>
                  <span className="truncate text-xs">{address}</span>
                </span>
              </DropdownMenuLabel>
            </DropdownMenuGroup>
            <DropdownMenuSeparator />
            <DropdownMenuSub>
              <DropdownMenuSubTrigger>
                {theme === 'dark' ? <MoonIcon /> : theme === 'light' ? <SunIcon /> : <MonitorIcon />}
                {t('admin.theme')}
              </DropdownMenuSubTrigger>
              <DropdownMenuSubContent>
                <DropdownMenuRadioGroup value={theme} onValueChange={(value: ThemeChoice) => setTheme(value)}>
                  {themes.map(({ value, label, Icon }) => (
                    <DropdownMenuRadioItem key={value} value={value} closeOnClick>
                      <Icon />
                      {label}
                    </DropdownMenuRadioItem>
                  ))}
                </DropdownMenuRadioGroup>
              </DropdownMenuSubContent>
            </DropdownMenuSub>
            <DropdownMenuSub>
              <DropdownMenuSubTrigger>
                <LanguagesIcon />
                {t('admin.language')}
              </DropdownMenuSubTrigger>
              <DropdownMenuSubContent className="max-h-80">
                <DropdownMenuRadioGroup value={language} onValueChange={(value: string) => chooseLanguage(value)}>
                  {languages.map((item) => (
                    <DropdownMenuRadioItem key={item.code} value={item.code} lang={item.code} closeOnClick>
                      {item.name}
                    </DropdownMenuRadioItem>
                  ))}
                </DropdownMenuRadioGroup>
              </DropdownMenuSubContent>
            </DropdownMenuSub>
            <DropdownMenuSeparator />
            <DropdownMenuItem onClick={signOut} disabled={signingOut}>
              <LogOutIcon className="rtl:-scale-x-100" />
              {t('admin.signOut')}
            </DropdownMenuItem>
            {app?.version && (
              <>
                <DropdownMenuSeparator />
                <DropdownMenuGroup>
                  <DropdownMenuLabel className="flex items-center gap-2 px-1.5 py-1 text-xs font-normal">
                    <ServerIcon aria-hidden="true" className="size-3.5" />
                    <span className="truncate">{t('admin.serverVersion', { version: app.version })}</span>
                  </DropdownMenuLabel>
                </DropdownMenuGroup>
              </>
            )}
          </DropdownMenuContent>
        </DropdownMenu>
      </SidebarMenuItem>
    </SidebarMenu>
  )
}

function isActive(pathname: string, path: string): boolean {
  return path === '' ? pathname === '/' : sectionAt(pathname)?.path === path
}

/** One page in the sidebar: a link, or, where this install can't have it, shown disabled with why. */
function NavItem({ section, to, active, iconOnly }: { section: Section; to: string; active: boolean; iconOnly: boolean }) {
  const t = useT()
  const bundled = useBundled()
  const label = t(section.label)
  if (section.bundledOnly && bundled === false) {
    // Shown, not hidden, so it's plain what this install can't do.
    return (
      <SidebarMenuItem>
        <Unavailable reason={iconOnly ? t('admin.bundledOnly.item', { section: label }) : t('admin.bundledOnly')}>
          <SidebarMenuButton aria-label={label} isActive={active}>
            <section.icon />
            <span>{label}</span>
          </SidebarMenuButton>
        </Unavailable>
      </SidebarMenuItem>
    )
  }
  return (
    <SidebarMenuItem>
      <SidebarMenuButton isActive={active} tooltip={label} render={<NavLink to={to} end={section.path === ''} />}>
        <section.icon />
        <span>{label}</span>
      </SidebarMenuButton>
    </SidebarMenuItem>
  )
}

/**
 * Pages under one full sidebar button of their own, which opens them beneath it; it opens by itself
 * while one of them is showing.
 */
function NavFold({ fold, pathname }: { fold: SectionFold; pathname: string }) {
  const t = useT()
  const holdsActive = fold.sections.some((section) => isActive(pathname, section.path))
  const [open, setOpen] = useState(holdsActive)
  const [wasActive, setWasActive] = useState(holdsActive)
  if (holdsActive !== wasActive) {
    setWasActive(holdsActive)
    if (holdsActive) setOpen(true)
  }
  return (
    <Collapsible open={open} onOpenChange={setOpen} render={<SidebarMenuItem />}>
      <CollapsibleTrigger render={<SidebarMenuButton />} className="[&[data-panel-open]>svg:last-child]:rotate-90 rtl:[&[data-panel-open]>svg:last-child]:-rotate-90">
        <fold.icon />
        <span>{t(fold.label)}</span>
        <ChevronRightIcon aria-hidden="true" className="ms-auto text-muted-foreground transition-transform duration-(--motion-fast) ease-motion rtl:-scale-x-100" />
      </CollapsibleTrigger>
      <CollapsibleContent>
        <SidebarMenu className="ms-3.5 w-auto border-s border-sidebar-border py-0.5 ps-2.5">
          {fold.sections.map((section) => (
            <NavItem key={section.path} section={section} to={`/${section.path}`} active={isActive(pathname, section.path)} iconOnly={false} />
          ))}
        </SidebarMenu>
      </CollapsibleContent>
    </Collapsible>
  )
}

/** The server's pages, in their groups. As icons there is no room to fold, so every page is its own icon. */
function ServerMenu({ pathname, iconOnly }: { pathname: string; iconOnly: boolean }) {
  const t = useT()
  const item = (section: Section) => (
    <NavItem key={section.path} section={section} to={`/${section.path}`} active={isActive(pathname, section.path)} iconOnly={iconOnly} />
  )
  return SECTION_GROUPS.map((group, index) => (
    <SidebarGroup key={group.label ?? index}>
      {group.label !== null && <SidebarGroupLabel>{t(group.label)}</SidebarGroupLabel>}
      <SidebarGroupContent>
        <SidebarMenu>
          {group.items.map((entry) =>
            !isFold(entry) ? item(entry) : iconOnly ? entry.sections.map(item) : <NavFold key={entry.label} fold={entry} pathname={pathname} />,
          )}
        </SidebarMenu>
      </SidebarGroupContent>
    </SidebarGroup>
  ))
}

/**
 * The open domain's name, which opens a search of every domain; picking one opens the same page of it
 * (its first page from a page only one domain has, such as a mailbox's).
 */
function DomainSwitcher({ domain, page, iconOnly }: { domain: string; page: string; iconOnly: boolean }) {
  const t = useT()
  const navigate = useNavigate()
  const { isMobile } = useSidebar()
  const { data } = useDomains()
  const [open, setOpen] = useState(false)
  const domains = (data ?? []).map((item) => item.domain)

  function pick(next: string) {
    setOpen(false)
    if (next !== domain) void navigate(domainPath(next, page || DOMAIN_HOME))
  }

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger
        render={
          <SidebarMenuButton
            size="lg"
            aria-label={t('admin.nav.switchDomain', { domain })}
            tooltip={{ children: domain, hidden: !iconOnly }}
            className="data-popup-open:bg-sidebar-accent data-popup-open:text-sidebar-accent-foreground"
          />
        }
      >
        <span className="flex size-8 shrink-0 items-center justify-center rounded-md border bg-background text-foreground">
          <GlobeIcon className="size-4" />
        </span>
        <span className="min-w-0 flex-1 truncate text-start font-medium">{domain}</span>
        <ChevronsUpDownIcon className="ms-auto text-muted-foreground" />
      </PopoverTrigger>
      <PopoverContent side={iconOnly && !isMobile ? 'inline-end' : 'bottom'} align="start" className={cn('flex max-h-80 flex-col p-0', iconOnly && !isMobile ? 'w-64' : 'w-(--anchor-width)')}>
        <Command open inline autoHighlight="always" items={domains}>
          <CommandInput aria-label={t('admin.nav.findDomain')} placeholder={t('admin.nav.findDomain')} />
          <CommandEmpty>{t('admin.command.noMatch')}</CommandEmpty>
          <CommandList>
            {(item: string) => (
              <CommandItem key={item} value={item} onClick={() => pick(item)}>
                <GlobeIcon aria-hidden="true" />
                <span className="min-w-0 truncate">{item}</span>
                {item === domain && <CheckIcon aria-hidden="true" className="ms-auto" />}
              </CommandItem>
            )}
          </CommandList>
        </Command>
      </PopoverContent>
    </Popover>
  )
}

/** A domain's own sidebar, as it replaces the server's: back to every domain, the switcher, its pages. */
function DomainMenu({ domain, page, iconOnly }: { domain: string; page: string; iconOnly: boolean }) {
  const t = useT()
  return (
    <>
      <SidebarGroup>
        <SidebarMenu>
          <SidebarMenuItem>
            <SidebarMenuButton tooltip={t('admin.nav.allDomains')} render={<Link to="/domains" />} className="text-muted-foreground">
              <ArrowLeftIcon className="rtl:-scale-x-100" />
              <span>{t('admin.nav.allDomains')}</span>
            </SidebarMenuButton>
          </SidebarMenuItem>
          <SidebarMenuItem>
            <DomainSwitcher domain={domain} page={page} iconOnly={iconOnly} />
          </SidebarMenuItem>
        </SidebarMenu>
      </SidebarGroup>
      <SidebarGroup>
        <SidebarGroupContent>
          <SidebarMenu aria-label={t('admin.domains.pagesOf', { domain })}>
            {DOMAIN_PAGES.map((item) => (
              <NavItem key={item.path} section={item} to={domainPath(domain, item.path)} active={item.path === page} iconOnly={iconOnly} />
            ))}
          </SidebarMenu>
        </SidebarGroupContent>
      </SidebarGroup>
    </>
  )
}

function Navigation() {
  const t = useT()
  const { pathname } = useLocation()
  const { isMobile, state } = useSidebar()
  const iconOnly = state === 'collapsed' && !isMobile
  const open = domainAt(pathname)
  return (
    // One landmark for the whole sidebar, the brand and the account menu included.
    <nav aria-label={t('admin.title')} className="flex min-h-0 flex-1 flex-col">
      <SidebarHeader className="min-h-(--pane-bar) flex-row items-center border-b px-3 group-data-[collapsible=icon]:px-2">
        <Link to="/" aria-label={t('admin.section.overview')} className="flex min-w-0 rounded-md text-sm outline-none focus-visible:ring-2 focus-visible:ring-ring">
          <SidebarBrand collapsed={iconOnly} />
        </Link>
      </SidebarHeader>
      <SidebarContent>
        {open === null ? <ServerMenu pathname={pathname} iconOnly={iconOnly} /> : <DomainMenu domain={open.domain} page={open.page} iconOnly={iconOnly} />}
      </SidebarContent>
      <SidebarFooter className="border-t">
        <NavUser />
      </SidebarFooter>
    </nav>
  )
}

/** The tab's title follows the page: "Mailboxes · Eigenpost admin". */
function useDocumentTitle(section: string) {
  const t = useT()
  useBrand()
  const name = brand.name
  useEffect(() => {
    document.title = t('admin.documentTitle', { section, brand: name })
  }, [t, section, name])
}

function TopBar() {
  const t = useT()
  const { pathname } = useLocation()
  const tail = useTrailTail()
  const crumbs = trailAt(pathname, tail)
  const text = (crumb: (typeof crumbs)[number]) => (typeof crumb.label === 'string' ? t(crumb.label) : crumb.label.text)
  const last = crumbs.at(-1)
  useDocumentTitle(last ? text(last) : t('admin.title'))
  return (
    <header className="flex h-pane-bar shrink-0 items-center gap-2 border-b px-3">
      <SidebarTrigger />
      <nav aria-label={t('admin.trail')} className="min-w-0">
        <ol className="flex min-w-0 items-center gap-1 text-sm">
          {crumbs.map((crumb, index) => {
            const isLast = index === crumbs.length - 1
            return (
              <li key={index} className={cn('flex min-w-0 items-center gap-1', index < crumbs.length - 2 && 'max-sm:hidden')}>
                {crumb.to !== undefined && !isLast ? (
                  <Link
                    to={crumb.to}
                    className="truncate rounded-sm text-muted-foreground outline-none hover:text-foreground hover:underline underline-offset-4 focus-visible:ring-2 focus-visible:ring-ring"
                  >
                    {text(crumb)}
                  </Link>
                ) : (
                  <span aria-current={isLast ? 'page' : undefined} className={cn('truncate', isLast ? 'font-medium' : 'text-muted-foreground')}>
                    {text(crumb)}
                  </span>
                )}
                {!isLast && <ChevronRightIcon aria-hidden="true" className="size-3.5 shrink-0 text-muted-foreground rtl:-scale-x-100" />}
              </li>
            )
          })}
        </ol>
      </nav>
      <span className="ms-auto flex shrink-0 items-center">
        <CommandMenu />
      </span>
    </header>
  )
}

export function AdminShell() {
  return (
    <AppInfoProvider>
      <ShellFrame />
    </AppInfoProvider>
  )
}

function ShellFrame() {
  const t = useT()
  return (
    <DomainsProvider>
      <SidebarProvider className="h-app">
        <a
          href="#content"
          className="fixed start-2 top-2 z-[60] -translate-y-16 rounded-md bg-background px-3 py-2 text-sm font-medium shadow-md ring-1 ring-foreground/10 focus-visible:translate-y-0 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
        >
          {t('admin.skipToContent')}
        </a>
        <CloseMenuOnNavigate />
        <Sidebar collapsible="icon">
          <Navigation />
          <SidebarRail />
        </Sidebar>
        <SidebarInset className="min-h-0 min-w-0 overflow-hidden">
          <TopBar />
          {/* A size container: the pages' tables turn into stacked rows by the room they have, which the
              sidebar's width changes as much as the screen's. */}
          <div id="content" tabIndex={-1} className="@container relative min-h-0 min-w-0 flex-1 overflow-y-auto p-4 outline-none sm:p-6">
            <Outlet />
          </div>
        </SidebarInset>
      </SidebarProvider>
    </DomainsProvider>
  )
}

/** Signed in here, but not an administrator: only Sign out. */
export function NotAdministrator() {
  const t = useT()
  const { signOut, signingOut } = useSignOut()
  return (
    <AuthShell title={t('admin.title')}>
      <p className="mb-4 text-sm text-muted-foreground">{t('auth.errors.administratorRequired')}</p>
      <Button type="button" variant="outline" className="w-full" disabled={signingOut} onClick={signOut}>
        {t('admin.signOut')}
      </Button>
    </AuthShell>
  )
}
