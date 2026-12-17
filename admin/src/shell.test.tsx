/** The admin app's frame: grouped sidebar, the user menu, the trail, the command menu, and bundled-only pages. */
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { getOverview, getSettings, listMailboxes, listUsers, logout } from '@eigenpost/api'
import { ADMIN_ADDRESS, currentUrl, domain, renderApp, signedInAdmin } from '@/test-render'
import { getTheme, setTheme } from '@/device-prefs'

vi.mock('@eigenpost/api', () => import('@/test-api').then((m) => m.mockedApi()))

const OVERVIEW = {
  counts: { domains: 2, mailboxes: 3, aliases: 1, administrators: 1, queued: 0 },
  attention: [],
  version: 'v0.0.15',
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
    renderApp('/users')
    await screen.findByRole('navigation', { name: 'Administration' })
    await waitFor(() => expect(document.title).toMatch(/^Users · .* admin$/))
  })

  it('opens a fold by itself while one of its pages shows', async () => {
    renderApp('/keys')
    const nav = await screen.findByRole('navigation', { name: 'Administration' })
    expect(within(nav).getByRole('button', { name: 'Server settings' })).toHaveAttribute('aria-expanded', 'true')
    expect(within(nav).getByRole('link', { name: 'Keys' })).toHaveAttribute('aria-current', 'page')
    expect(within(nav).getByRole('button', { name: 'Mail settings' })).toHaveAttribute('aria-expanded', 'false')
  })

  it('shows a domain’s own menu while it is open, and its switcher keeps the page', async () => {
    const user = userEvent.setup({ pointerEventsCheck: 0 })
    renderApp('/domains/example.org/checks')
    const nav = await screen.findByRole('navigation', { name: 'Administration' })
    expect(within(nav).getByRole('link', { name: 'All domains' })).toHaveAttribute('href', '/domains')
    expect(within(nav).getByRole('link', { name: 'Signing keys' })).toHaveAttribute('href', '/domains/example.org/signing-keys')
    expect(within(nav).queryByRole('link', { name: 'Users' })).not.toBeInTheDocument()
    await user.click(within(nav).getByRole('button', { name: 'Switch domain: example.org' }))
    await user.click(await screen.findByRole('option', { name: 'example.net' }))
    await waitFor(() => expect(currentUrl().pathname).toBe('/domains/example.net/checks'))
  })

  it('sends an old Settings address to the page’s own, keeping the query and the # part', async () => {
    renderApp('/settings/keys?from=mail#rotate')
    await waitFor(() => expect(currentUrl().pathname).toBe('/keys'))
    expect(currentUrl().search).toBe('?from=mail')
    expect(currentUrl().hash).toBe('#rotate')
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
    expect(within(trail).getByRole('link', { name: 'example.net' })).toHaveAttribute('href', '/domains/example.net/mailboxes')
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
    await user.click(await screen.findByRole('button', { name: 'Search pages, domains and mailboxes' }))
    const dialog = await screen.findByRole('dialog', { name: 'Go to' })
    await user.type(within(dialog).getByRole('combobox', { name: 'Search' }), 'bob@')
    await user.click(await within(dialog).findByRole('option', { name: 'bob@example.net' }))
    await waitFor(() => expect(currentUrl().pathname).toBe('/domains/example.net/mailboxes/bob%40example.net/addresses'))
  })
})

describe('Admin shell: a server Eigenpost did not install', () => {
  beforeEach(() => {
    signedInAdmin({ app: { bundled: false, version: null } })
    vi.mocked(getSettings).mockReturnValue(new Promise(() => {}))
  })

  it('shows the mail-server pages in the sidebar disabled, with the reason', async () => {
    renderApp('/users')
    const nav = await screen.findByRole('navigation', { name: 'Administration' })
    for (const name of ['Domains', 'Outgoing mail', 'Deliverability', 'Sign-ins']) {
      const item = await within(nav).findByRole('button', { name })
      expect(item).toHaveAttribute('aria-disabled', 'true')
      expect(item).toHaveAccessibleDescription('Not available on this server')
    }
    for (const name of ['Users', 'Access', 'Activity', 'Brands', 'Assistants', 'Sign-in providers']) {
      expect(within(nav).getByRole('link', { name })).toBeInTheDocument()
    }
  })

  it('opens such a page by its address as its title and the reason', async () => {
    renderApp('/outgoing')
    expect(await screen.findByRole('heading', { name: 'Outgoing mail', level: 1 })).toBeInTheDocument()
    expect(await screen.findByText('Not available on this server')).toBeInTheDocument()
  })
})
