/**
 * The admin app's frame, in the webmail's look: a sidebar with the server's pages, or, while a domain or a
 * brand is open, its own pages; pages that belong together sit under one collapse button, never under a
 * heading; collapsing to icons on a desktop and a sheet on a phone, ending
 * in the signed-in person's menu; beside it a top bar with the trail to the page (each part but the last
 * a link) and the command menu, then the open page.
 */
import { useEffect, useState, useSyncExternalStore, type ReactNode } from 'react'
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
  PaletteIcon,
  ServerIcon,
  SunIcon,
} from 'lucide-react'
import { listAccounts, listBrands, logout } from '@eigenpost/api'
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
import { foldKept, keepFold, keepLanguage, setTheme, useTheme, type ThemeChoice } from '@/device-prefs'
import { BRAND_MENU, DOMAIN_MENU, SERVER_MENU, brandAt, domainAt, isFold, sectionAt, trailAt, type MenuItem, type Section, type SectionFold } from '@/section-list'
import { DomainsProvider } from '@/domains-provider'
import { useTrailTail } from '@/trail'
import { CommandMenu } from '@/command-menu'
import { AppInfoProvider } from '@/app-info'
import { useAppInfo, useBundled } from '@/app-info-state'
import { Unavailable } from '@eigenpost/ui/components/unavailable'
import { Popover, PopoverContent, PopoverTrigger } from '@eigenpost/ui/components/popover'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@eigenpost/ui/components/collapsible'
import { Command, CommandEmpty, CommandInput, CommandItem, CommandList } from '@eigenpost/ui/components/command'
import { domainPath, useDomains } from '@/domains-state'
import { brandPath, type BrandPage } from '@/brand-pages'
import { UnavailableItem } from '@/data-table'
import { useAdminLoad } from '@/use-admin'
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

/** What the sidebar needs of a page: its name and mark, and whether it needs the mail server here. */
type NavPage = Pick<Section, 'label' | 'icon' | 'bundledOnly'>

/** One page in the sidebar: a link, or, where this install can't have it, shown disabled with why. */
function NavItem({ page, to, active, iconOnly }: { page: NavPage; to: string; active: boolean; iconOnly: boolean }) {
  const t = useT()
  const bundled = useBundled()
  const label = t(page.label)
  if (page.bundledOnly && bundled === false) {
    // Shown, not hidden, so it's plain what this install can't do.
    return (
      <SidebarMenuItem>
        <Unavailable reason={iconOnly ? t('admin.bundledOnly.item', { section: label }) : t('admin.bundledOnly')}>
          <SidebarMenuButton aria-label={label} isActive={active}>
            <page.icon />
            <span>{label}</span>
          </SidebarMenuButton>
        </Unavailable>
      </SidebarMenuItem>
    )
  }
  return (
    <SidebarMenuItem>
      <SidebarMenuButton isActive={active} tooltip={label} render={<NavLink to={to} end />}>
        <page.icon />
        <span>{label}</span>
      </SidebarMenuButton>
    </SidebarMenuItem>
  )
}

/**
 * Pages under one full sidebar button of their own, which opens them beneath it; it opens by itself
 * while one of them is showing, and otherwise stays as it was last left on this device.
 */
function NavFold({ fold, scope, to, isActive: active }: { fold: SectionFold; scope: string; to: (path: string) => string; isActive: (path: string) => boolean }) {
  const t = useT()
  const name = `${scope}:${fold.label}`
  const holdsActive = fold.sections.some((section) => active(section.path))
  const [open, setOpen] = useState(() => holdsActive || foldKept(name) === true)
  const [wasActive, setWasActive] = useState(holdsActive)
  if (holdsActive !== wasActive) {
    setWasActive(holdsActive)
    if (holdsActive) setOpen(true)
  }
  return (
    <Collapsible
      open={open}
      onOpenChange={(next: boolean) => {
        setOpen(next)
        keepFold(name, next)
      }}
      render={<SidebarMenuItem />}
    >
      <CollapsibleTrigger render={<SidebarMenuButton />} className="[&[data-panel-open]>svg:last-child]:rotate-90 rtl:[&[data-panel-open]>svg:last-child]:-rotate-90">
        <fold.icon />
        <span>{t(fold.label)}</span>
        <ChevronRightIcon aria-hidden="true" className="ms-auto text-muted-foreground transition-transform duration-(--motion-fast) ease-motion rtl:-scale-x-100" />
      </CollapsibleTrigger>
      <CollapsibleContent>
        <SidebarMenu className="ms-3.5 w-auto border-s border-sidebar-border py-0.5 ps-2.5">
          {fold.sections.map((section) => (
            <NavItem key={section.path} page={section} to={to(section.path)} active={active(section.path)} iconOnly={false} />
          ))}
        </SidebarMenu>
      </CollapsibleContent>
    </Collapsible>
  )
}

/** In the icon-only sidebar a collapse button is its icon, its pages in a flyout beside it. */
function NavFlyout({ fold, to, isActive: active }: { fold: SectionFold; to: (path: string) => string; isActive: (path: string) => boolean }) {
  const t = useT()
  const bundled = useBundled()
  const label = t(fold.label)
  return (
    <SidebarMenuItem>
      <DropdownMenu>
        <DropdownMenuTrigger render={<SidebarMenuButton aria-label={label} tooltip={label} isActive={fold.sections.some((section) => active(section.path))} />}>
          <fold.icon />
          <span>{label}</span>
        </DropdownMenuTrigger>
        <DropdownMenuContent side="inline-end" align="start" sideOffset={4} className="w-56">
          <DropdownMenuGroup>
            <DropdownMenuLabel>{label}</DropdownMenuLabel>
            {fold.sections.map((section) =>
              section.bundledOnly && bundled === false ? (
                <UnavailableItem key={section.path} reason={t('admin.bundledOnly')}>
                  {t(section.label)}
                </UnavailableItem>
              ) : (
                <DropdownMenuItem key={section.path} render={<Link to={to(section.path)} />}>
                  <section.icon />
                  {t(section.label)}
                </DropdownMenuItem>
              ),
            )}
          </DropdownMenuGroup>
        </DropdownMenuContent>
      </DropdownMenu>
    </SidebarMenuItem>
  )
}

/** A sidebar's pages: single pages as buttons, groups of pages as collapse buttons. No headings. */
function Menu({
  items,
  scope,
  label,
  to,
  isActive: active,
  iconOnly,
}: {
  items: readonly MenuItem[]
  /** Which sidebar, so each keeps its own open buttons. */
  scope: string
  label?: string
  to: (path: string) => string
  isActive: (path: string) => boolean
  iconOnly: boolean
}) {
  return (
    <SidebarGroup>
      <SidebarGroupContent>
        <SidebarMenu aria-label={label}>
          {items.map((item) =>
            !isFold(item) ? (
              <NavItem key={item.path} page={item} to={to(item.path)} active={active(item.path)} iconOnly={iconOnly} />
            ) : iconOnly ? (
              <NavFlyout key={item.label} fold={item} to={to} isActive={active} />
            ) : (
              <NavFold key={item.label} fold={item} scope={scope} to={to} isActive={active} />
            ),
          )}
        </SidebarMenu>
      </SidebarGroupContent>
    </SidebarGroup>
  )
}

/**
 * The open domain's or brand's name, which opens a search of all of them; picking one opens the same
 * page of it.
 */
function Switcher({
  current,
  choices,
  icon: Icon,
  label,
  findLabel,
  iconOnly,
  onPick,
}: {
  current: { value: string; label: string }
  choices: ReadonlyArray<{ value: string; label: string }>
  icon: typeof GlobeIcon
  label: string
  findLabel: string
  iconOnly: boolean
  onPick: (value: string) => void
}) {
  const t = useT()
  const { isMobile } = useSidebar()
  const [open, setOpen] = useState(false)

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger
        render={
          <SidebarMenuButton
            size="lg"
            aria-label={label}
            tooltip={{ children: current.label, hidden: !iconOnly }}
            className="data-popup-open:bg-sidebar-accent data-popup-open:text-sidebar-accent-foreground"
          />
        }
      >
        <span className="flex size-8 shrink-0 items-center justify-center rounded-md border bg-background text-foreground">
          <Icon className="size-4" />
        </span>
        <span className="min-w-0 flex-1 truncate text-start font-medium">{current.label}</span>
        <ChevronsUpDownIcon className="ms-auto text-muted-foreground" />
      </PopoverTrigger>
      <PopoverContent side={iconOnly && !isMobile ? 'inline-end' : 'bottom'} align="start" className={cn('flex max-h-80 flex-col p-0', iconOnly && !isMobile ? 'w-64' : 'w-(--anchor-width)')}>
        <Command open inline autoHighlight="always" items={choices} itemToStringValue={(item: { label: string }) => item.label}>
          <CommandInput aria-label={findLabel} placeholder={findLabel} />
          <CommandEmpty>{t('admin.command.noMatch')}</CommandEmpty>
          <CommandList>
            {(item: { value: string; label: string }) => (
              <CommandItem
                key={item.value}
                value={item}
                onClick={() => {
                  setOpen(false)
                  if (item.value !== current.value) onPick(item.value)
                }}
              >
                <Icon aria-hidden="true" />
                <span className="min-w-0 truncate">{item.label}</span>
                {item.value === current.value && <CheckIcon aria-hidden="true" className="ms-auto" />}
              </CommandItem>
            )}
          </CommandList>
        </Command>
      </PopoverContent>
    </Popover>
  )
}

/** Back to a list, then the switcher, at the head of a domain's or brand's sidebar. */
function MenuHead({ back, backLabel, children }: { back: string; backLabel: string; children: ReactNode }) {
  return (
    <SidebarGroup>
      <SidebarMenu>
        <SidebarMenuItem>
          <SidebarMenuButton tooltip={backLabel} render={<Link to={back} />} className="text-muted-foreground">
            <ArrowLeftIcon className="rtl:-scale-x-100" />
            <span>{backLabel}</span>
          </SidebarMenuButton>
        </SidebarMenuItem>
        <SidebarMenuItem>{children}</SidebarMenuItem>
      </SidebarMenu>
    </SidebarGroup>
  )
}

/** A domain's own sidebar, as it replaces the server's: back to every domain, the switcher, its pages. */
function DomainMenu({ domain, page, iconOnly }: { domain: string; page: string; iconOnly: boolean }) {
  const t = useT()
  const navigate = useNavigate()
  const { data } = useDomains()
  const choices = (data ?? []).map((item) => ({ value: item.domain, label: item.domain }))
  return (
    <>
      <MenuHead back="/domains" backLabel={t('admin.nav.allDomains')}>
        <Switcher
          current={{ value: domain, label: domain }}
          choices={choices}
          icon={GlobeIcon}
          label={t('admin.nav.switchDomain', { domain })}
          findLabel={t('admin.nav.findDomain')}
          iconOnly={iconOnly}
          onPick={(next) => void navigate(domainPath(next, page))}
        />
      </MenuHead>
      <Menu
        items={DOMAIN_MENU}
        scope="domain"
        label={t('admin.domains.pagesOf', { domain })}
        to={(path) => domainPath(domain, path)}
        isActive={(path) => path === page}
        iconOnly={iconOnly}
      />
    </>
  )
}

/** A brand's own sidebar: back to every brand, the switcher, its pages. */
function BrandMenu({ id, page, iconOnly }: { id: string; page: BrandPage; iconOnly: boolean }) {
  const t = useT()
  const navigate = useNavigate()
  const brands = useAdminLoad(listBrands)
  const choices = (brands.data ?? []).map((item) => ({ value: item.id, label: item.name }))
  const name = choices.find((item) => item.value === id)?.label ?? ''
  return (
    <>
      <MenuHead back="/brands" backLabel={t('admin.nav.allBrands')}>
        <Switcher
          current={{ value: id, label: name }}
          choices={choices}
          icon={PaletteIcon}
          label={t('admin.nav.switchBrand', { brand: name })}
          findLabel={t('admin.nav.findBrand')}
          iconOnly={iconOnly}
          onPick={(next) => void navigate(brandPath(next, page))}
        />
      </MenuHead>
      <SidebarGroup>
        <SidebarGroupContent>
          <SidebarMenu aria-label={t('admin.nav.pagesOfBrand', { brand: name })}>
            {BRAND_MENU.map((item) => (
              <NavItem key={item.path} page={item} to={brandPath(id, item.path)} active={item.path === page} iconOnly={iconOnly} />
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
  const domain = domainAt(pathname)
  const brandOpen = brandAt(pathname)
  return (
    // One landmark for the whole sidebar, the brand and the account menu included.
    <nav aria-label={t('admin.title')} className="flex min-h-0 flex-1 flex-col">
      <SidebarHeader className="min-h-(--pane-bar) flex-row items-center border-b px-3 group-data-[collapsible=icon]:px-2">
        <Link to="/" aria-label={t('admin.section.overview')} className="flex min-w-0 rounded-md text-sm outline-none focus-visible:ring-2 focus-visible:ring-ring">
          <SidebarBrand collapsed={iconOnly} />
        </Link>
      </SidebarHeader>
      <div className="px-2 pt-2 group-data-[collapsible=icon]:flex group-data-[collapsible=icon]:justify-center">
        <CommandMenu iconOnly={iconOnly} />
      </div>
      <SidebarContent>
        {domain !== null ? (
          <DomainMenu domain={domain.domain} page={domain.page} iconOnly={iconOnly} />
        ) : brandOpen !== null ? (
          <BrandMenu id={brandOpen.id} page={brandOpen.page} iconOnly={iconOnly} />
        ) : (
          <Menu items={SERVER_MENU} scope="server" to={(path) => `/${path}`} isActive={(path) => isActive(pathname, path)} iconOnly={iconOnly} />
        )}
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
