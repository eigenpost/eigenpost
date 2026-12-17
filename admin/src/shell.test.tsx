/** The admin app's frame: the sidebars and their collapse buttons, old addresses, the user menu, the trail, the command menu, and bundled-only pages. */
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { getOverview, getSettings, listBrands, listMailboxes, listUsers, logout } from '@eigenpost/api'
import type { AdminBrand } from '@eigenpost/api/types'
import { ADMIN_ADDRESS, currentUrl, domain, renderApp, signedInAdmin } from '@/test-render'
import { getTheme, setTheme } from '@/device-prefs'
import { DOMAIN_PAGES, MOVED_DOMAIN_PAGES, MOVED_PAGES, SECTIONS } from '@/section-list'

vi.mock('@eigenpost/api', () => import('@/test-api').then((m) => m.mockedApi()))

const OVERVIEW = {
  counts: { domains: 2, mailboxes: 3, aliases: 1, administrators: 1, queued: 0 },
  attention: [],
  version: 'v0.0.15',
}

function brand(id: string, name: string): AdminBrand {
  return { id, name, accent: null, accentDark: null, radius: null, logoUrl: null, logoDarkUrl: null, iconUrl: null, markUrl: null, markDarkUrl: null, faviconUrl: null, language: null, hosts: [], domains: [], users: [] }
}

beforeEach(() => {
  vi.clearAllMocks()
  localStorage.clear()
  setTheme('system')
  signedInAdmin({ domains: [domain('example.org'), domain('example.net')] })
  vi.mocked(getOverview).mockResolvedValue(OVERVIEW)
  vi.mocked(listUsers).mockResolvedValue([])
})

describe('Admin shell: the sidebar', () => {
  it('names the tab after the page', async () => {
    renderApp('/people')
    await screen.findByRole('navigation', { name: 'Administration' })
    await waitFor(() => expect(document.title).toMatch(/^Everyone · .* admin$/))
  })

  it('has Overview, then a collapse button per part of the system, and no headings', async () => {
    renderApp('/')
    const nav = await screen.findByRole('navigation', { name: 'Administration' })
    // The brand's mark leads to the Overview too; the menu's own link is the last.
    expect(within(nav).getAllByRole('link', { name: 'Overview' }).at(-1)).toHaveAttribute('aria-current', 'page')
    for (const name of ['Directory', 'Queue', 'Observability', 'Security', 'Integrations', 'Settings']) {
      expect(within(nav).getByRole('button', { name })).toHaveAttribute('aria-expanded', 'false')
    }
    expect(within(nav).queryByRole('heading')).not.toBeInTheDocument()
  })

  it('opens the collapse button holding the page by itself', async () => {
    renderApp('/keys')
    const nav = await screen.findByRole('navigation', { name: 'Administration' })
    expect(within(nav).getByRole('button', { name: 'Security' })).toHaveAttribute('aria-expanded', 'true')
    expect(within(nav).getByRole('link', { name: 'Encryption keys' })).toHaveAttribute('aria-current', 'page')
    expect(within(nav).getByRole('button', { name: 'Directory' })).toHaveAttribute('aria-expanded', 'false')
  })

  it('remembers a collapse button left open', async () => {
    const user = userEvent.setup({ pointerEventsCheck: 0 })
    const { unmount } = renderApp('/')
    const nav = await screen.findByRole('navigation', { name: 'Administration' })
    await user.click(within(nav).getByRole('button', { name: 'Integrations' }))
    expect(within(nav).getByRole('link', { name: 'DNS provider' })).toHaveAttribute('href', '/dns')
    unmount()
    renderApp('/')
    const again = await screen.findByRole('navigation', { name: 'Administration' })
    expect(within(again).getByRole('button', { name: 'Integrations' })).toHaveAttribute('aria-expanded', 'true')
  })

  it('shows each collapse button as an icon with its pages in a flyout while the sidebar is icons only', async () => {
    const user = userEvent.setup({ pointerEventsCheck: 0 })
    renderApp('/')
    const nav = await screen.findByRole('navigation', { name: 'Administration' })
    // The top bar's trigger and the sidebar's rail both fold it.
    await user.click(screen.getAllByRole('button', { name: 'Toggle sidebar' })[0]!)
    await user.click(within(nav).getByRole('button', { name: 'Security' }))
    const flyout = await screen.findByRole('menu')
    expect(within(flyout).getByText('Security')).toBeInTheDocument()
    await user.click(within(flyout).getByRole('menuitem', { name: 'Certificates' }))
    await waitFor(() => expect(currentUrl().pathname).toBe('/certificates'))
  })

  it('shows a domain’s own menu while it is open, and its switcher keeps the page', async () => {
    const user = userEvent.setup({ pointerEventsCheck: 0 })
    renderApp('/domains/example.org/health')
    const nav = await screen.findByRole('navigation', { name: 'Administration' })
    expect(within(nav).getByRole('link', { name: 'All domains' })).toHaveAttribute('href', '/domains')
    expect(within(nav).getByRole('button', { name: 'Observability' })).toHaveAttribute('aria-expanded', 'true')
    expect(within(nav).getByRole('link', { name: 'Health checks' })).toHaveAttribute('aria-current', 'page')
    expect(within(nav).getByRole('link', { name: 'Queue' })).toHaveAttribute('href', '/domains/example.org/queue')
    expect(within(nav).queryByRole('link', { name: 'Everyone' })).not.toBeInTheDocument()
    await user.click(within(nav).getByRole('button', { name: 'Switch domain: example.org' }))
    await user.click(await screen.findByRole('option', { name: 'example.net' }))
    await waitFor(() => expect(currentUrl().pathname).toBe('/domains/example.net/health'))
  })

  it('shows a brand’s own menu while it is open, and its switcher keeps the page', async () => {
    const user = userEvent.setup({ pointerEventsCheck: 0 })
    vi.mocked(listBrands).mockResolvedValue([brand('b1', 'Acme'), brand('b2', 'Example')])
    renderApp('/brands/b1/colours')
    const nav = await screen.findByRole('navigation', { name: 'Administration' })
    expect(within(nav).getByRole('link', { name: 'All brands' })).toHaveAttribute('href', '/brands')
    expect(within(nav).getByRole('link', { name: 'Colours' })).toHaveAttribute('aria-current', 'page')
    await user.click(await within(nav).findByRole('button', { name: 'Switch brand: Acme' }))
    await user.click(await screen.findByRole('option', { name: 'Example' }))
    await waitFor(() => expect(currentUrl().pathname).toBe('/brands/b2/colours'))
  })
})

describe('Admin shell: old addresses', () => {
  const cases: Array<[string, string]> = [
    ...Object.entries(MOVED_PAGES).map(([from, to]): [string, string] => [`/${from}`, to]),
    ...Object.entries(MOVED_DOMAIN_PAGES).map(([from, to]): [string, string] => [`/domains/example.org/${from}`, `/domains/example.org/${to}`]),
    ['/settings/access#human-check', '/human-check'],
    ['/settings/dns#certificates', '/certificates'],
    ['/outgoing#outgoing-hold-rules', '/hold-rules'],
    ['/outgoing#outgoing-history', '/delivery-log'],
    ['/domains/example.org/mailboxes/alice%40example.org/access', '/domains/example.org/mailboxes/alice%40example.org/security'],
  ]

  it.each(cases)('sends %s to %s', async (from, to) => {
    renderApp(from)
    await waitFor(() => expect(currentUrl().pathname).toBe(to))
  })

  it('keeps the query and the # part', async () => {
    renderApp('/settings/keys?from=mail#rotate')
    await waitFor(() => expect(currentUrl().pathname).toBe('/keys'))
    expect(currentUrl().search).toBe('?from=mail')
    expect(currentUrl().hash).toBe('#rotate')
  })

  it('opens every page of the admin before this one at its own address', () => {
    const before = ['', 'users', 'domains', 'outgoing', 'deliverability', 'sign-ins', 'activity', 'brands']
    const settings = ['access', 'blocklist', 'sign-in-providers', 'assistants', 'mail', 'system-emails', 'dns', 'admin-app', 'keys'].map((page) => `settings/${page}`)
    const pages = new Set(SECTIONS.map((section) => section.path))
    for (const path of [...before, ...settings]) expect(pages.has(path) || path in MOVED_PAGES).toBe(true)
    const domainPages = new Set(DOMAIN_PAGES.map((page) => page.path))
    for (const path of ['mailboxes', 'addresses', 'system-addresses', 'import', 'access', 'checks', 'dns', 'signing-keys']) {
      expect(domainPages.has(path) || path in MOVED_DOMAIN_PAGES).toBe(true)
    }
  })
})

describe('Admin shell: the user menu', () => {
  async function openMenu() {
    // Menus animate in; jsdom never ends the animation's pointer-events: none.
    const user = userEvent.setup({ pointerEventsCheck: 0 })
    renderApp('/')
    const trigger = await within(await screen.findByRole('navigation', { name: 'Administration' })).findByRole('button', { name: ADMIN_ADDRESS })
    await user.click(trigger)
    return { user, menu: await screen.findByRole('menu') }
  }

  it('opens with the person, Theme, Language, Sign out and the server version', async () => {
    // A label outside a menu group once crashed the whole menu on opening.
    const { menu } = await openMenu()
    expect(within(menu).getAllByText(ADMIN_ADDRESS).length).toBeGreaterThan(0)
    // The webmail can live at several addresses, so the menu doesn't link one.
    expect(within(menu).queryByRole('menuitem', { name: /Open webmail/ })).not.toBeInTheDocument()
    expect(within(menu).getByRole('menuitem', { name: 'Theme' })).toBeInTheDocument()
    expect(within(menu).getByRole('menuitem', { name: 'Language' })).toBeInTheDocument()
    expect(within(menu).getByRole('menuitem', { name: 'Sign out' })).toBeInTheDocument()
    expect(within(menu).getByText('Mail server v0.0.15')).toBeInTheDocument()
  })

  it('switches the theme from its submenu, and the choice closes the menu', async () => {
    const { user, menu } = await openMenu()
    await user.click(within(menu).getByRole('menuitem', { name: 'Theme' }))
    const dark = await screen.findByRole('menuitemradio', { name: 'Dark' })
    expect(screen.getByRole('menuitemradio', { name: 'System' })).toHaveAttribute('aria-checked', 'true')
    expect(screen.getByRole('menuitemradio', { name: 'Light' })).toBeInTheDocument()
    dark.focus()
    await user.keyboard('{Enter}')
    expect(getTheme()).toBe('dark')
    expect(document.documentElement).toHaveClass('dark')
    await waitFor(() => expect(screen.queryByRole('menu')).not.toBeInTheDocument())
  })

  it('lists the languages in their own names', async () => {
    const { user, menu } = await openMenu()
    await user.click(within(menu).getByRole('menuitem', { name: 'Language' }))
    expect(await screen.findByRole('menuitemradio', { name: 'English' })).toHaveAttribute('aria-checked', 'true')
    expect(screen.getAllByRole('menuitemradio').length).toBeGreaterThan(5)
  })

  it('signs out, ending the session here', async () => {
    vi.mocked(logout).mockResolvedValue(undefined)
    const { user, menu } = await openMenu()
    await user.click(within(menu).getByRole('menuitem', { name: 'Sign out' }))
    await waitFor(() => expect(logout).toHaveBeenCalled())
    await waitFor(() => expect(currentUrl().pathname).toBe('/login'))
  })
})

describe('Admin shell: the trail', () => {
  it('shows Domains › domain › page on a domain’s page, every part but the last a link', async () => {
    vi.mocked(listMailboxes).mockResolvedValue([])
    renderApp('/domains/example.net/mailboxes')
    const trail = await screen.findByRole('navigation', { name: 'Breadcrumb' })
    expect(within(trail).getByRole('link', { name: 'Domains' })).toHaveAttribute('href', '/domains')
    expect(within(trail).getByRole('link', { name: 'example.net' })).toHaveAttribute('href', '/domains/example.net')
    expect(within(trail).getByText('Mailboxes')).toHaveAttribute('aria-current', 'page')
  })

})

describe('Admin shell: the command menu', () => {
  it('opens on Ctrl+K and goes to a page', async () => {
    const user = userEvent.setup()
    vi.mocked(listMailboxes).mockResolvedValue([])
    renderApp('/')
    await screen.findByRole('navigation', { name: 'Administration' })
    await user.keyboard('{Control>}k{/Control}')
    const dialog = await screen.findByRole('dialog', { name: 'Go to' })
    await user.type(within(dialog).getByRole('combobox', { name: 'Search' }), 'Activity')
    await user.click(await within(dialog).findByRole('option', { name: 'Activity' }))
    await waitFor(() => expect(currentUrl().pathname).toBe('/activity'))
  })

  it('finds a mailbox by its address and opens its page', async () => {
    const user = userEvent.setup()
    vi.mocked(listMailboxes).mockImplementation(async (name) =>
      name === 'example.net' ? [{ address: 'bob@example.net', addresses: [], disabled: false, system: false }] : [],
    )
    renderApp('/')
    await user.click(await screen.findByRole('button', { name: 'Search pages, domains, brands, mailboxes and people' }))
    const dialog = await screen.findByRole('dialog', { name: 'Go to' })
    await user.type(within(dialog).getByRole('combobox', { name: 'Search' }), 'bob@')
    await user.click(await within(dialog).findByRole('option', { name: 'bob@example.net' }))
    await waitFor(() => expect(currentUrl().pathname).toBe('/domains/example.net/mailboxes/bob%40example.net/overview'))
  })
})

describe('Admin shell: the command menu finds people', () => {
  it('finds someone who signed in by their address and opens them on People', async () => {
    const user = userEvent.setup()
    vi.mocked(listMailboxes).mockResolvedValue([])
    vi.mocked(listBrands).mockResolvedValue([])
    vi.mocked(listUsers).mockResolvedValue([{ id: 'u2', address: 'bob@example.com', administrator: false, twoFactor: false, twoFactorOnServer: false, createdAt: '2026-12-01T10:00:00Z' }])
    renderApp('/')
    await screen.findByRole('navigation', { name: 'Administration' })
    await user.keyboard('{Control>}k{/Control}')
    const dialog = await screen.findByRole('dialog', { name: 'Go to' })
    await user.type(within(dialog).getByRole('combobox', { name: 'Search' }), 'bob@example.com')
    await user.click(await within(dialog).findByRole('option', { name: 'bob@example.com' }))
    await waitFor(() => expect(currentUrl().pathname).toBe('/people'))
    expect(currentUrl().searchParams.get('q')).toBe('bob@example.com')
  })
})

describe('Admin shell: a server Eigenpost did not install', () => {
  beforeEach(() => {
    signedInAdmin({ app: { bundled: false, version: null } })
    vi.mocked(getSettings).mockReturnValue(new Promise(() => {}))
  })

  it('shows the mail-server pages in the sidebar disabled, with the reason', async () => {
    const user = userEvent.setup({ pointerEventsCheck: 0 })
    renderApp('/queue')
    const nav = await screen.findByRole('navigation', { name: 'Administration' })
    for (const name of ['Messages', 'Hold rules']) {
      const item = await within(nav).findByRole('button', { name })
      expect(item).toHaveAttribute('aria-disabled', 'true')
      expect(item).toHaveAccessibleDescription('Needs the mail server on this machine')
    }
    await user.click(within(nav).getByRole('button', { name: 'Directory' }))
    for (const name of ['Domains', 'Brands']) {
      expect(within(nav).getByRole('link', { name })).toBeInTheDocument()
    }
  })

  it('opens such a page by its address as its title and the reason', async () => {
    renderApp('/outgoing')
    expect(await screen.findByRole('heading', { name: 'Messages', level: 1 })).toBeInTheDocument()
    expect(await screen.findByText('Needs the mail server on this machine')).toBeInTheDocument()
  })

  it('opens a domain with its hosting pages disabled and its own settings open to change', async () => {
    const user = userEvent.setup({ pointerEventsCheck: 0 })
    renderApp('/domains/example.org/web-address')
    const nav = await screen.findByRole('navigation', { name: 'Administration' })
    expect(within(nav).getByRole('link', { name: 'Web address' })).toHaveAttribute('aria-current', 'page')
    expect(within(nav).getByRole('link', { name: 'Mail server' })).toHaveAttribute('href', '/domains/example.org/mail-server')
    await user.click(within(nav).getByRole('button', { name: 'Directory' }))
    expect(within(nav).getByRole('button', { name: 'Mailboxes' })).toHaveAccessibleDescription('Needs the mail server on this machine')
    expect(within(nav).getByRole('link', { name: 'People' })).toHaveAttribute('href', '/domains/example.org/people')
  })
})
