/** A brand's page: the design saved as typed or worked out, files checked and taken back, looks, and what each More options holds. */
import { fireEvent, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { listBrands, listDomains, updateBrand } from '@eigenpost/api'
import type { AdminBrand } from '@eigenpost/api/types'
import { accentReads, lookColours, readableShade } from '@/brand-colors'
import { domain, renderPage } from '@/test-render'
import { BrandEditor } from '@/sections/brands-section'

vi.mock('@eigenpost/api', () => import('@/test-api').then((m) => m.mockedApi()))

function brand(rest: Partial<AdminBrand> = {}): AdminBrand {
  return { id: 'b1', name: 'Example', accent: '#0a66c2', accentDark: null, radius: null, logoUrl: null, logoDarkUrl: null, iconUrl: null, markUrl: null, markDarkUrl: null, faviconUrl: null, language: null, hosts: [], domains: ['example.org'], users: [], ...rest }
}

const setup = () => userEvent.setup({ pointerEventsCheck: 0 })

/** One of the brand's pages: each shows its own part of the one form. */
function open(rest: Partial<AdminBrand> = {}, page = 'colours') {
  vi.mocked(listBrands).mockResolvedValue([brand(rest)])
  vi.mocked(updateBrand).mockResolvedValue(brand(rest))
  renderPage(<BrandEditor />, `/brands/b1/${page}`, { route: '/brands/:id/:page?' })
}

/** What the last Save sent: the design's fields. */
function sent() {
  const call = vi.mocked(updateBrand).mock.calls.at(-1)
  if (call === undefined) throw new Error('nothing saved')
  return call[1]
}

beforeEach(() => {
  vi.clearAllMocks()
  localStorage.clear()
  vi.mocked(listDomains).mockResolvedValue([domain('example.org')])
  vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(new Response(null, { headers: { 'content-type': 'image/svg+xml' } }))))
})

describe('Brand', () => {
  it('saves the name on the Overview', async () => {
    const user = setup()
    open({}, '')
    const name = await screen.findByLabelText('Name')
    // Cleared, then pasted in one go: each keystroke would redraw the whole preview.
    await user.clear(name)
    await user.paste('Acme')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(updateBrand).toHaveBeenCalled())
    expect(sent()).toMatchObject({ name: 'Acme' })
  })

  it('saves the accent, with the dark accent worked out when the accent is too faint on the dark page', async () => {
    const user = setup()
    open()
    const accent = await screen.findByLabelText('Accent colour')
    await user.clear(accent)
    await user.paste('#112233')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(updateBrand).toHaveBeenCalled())
    expect(sent()).toMatchObject({ accent: '#112233', removeLogo: false, removeMark: false, removeMarkDark: false })
    expect(accentReads('#112233', '#0a0a0a')).toBe(false)
    expect(sent().accentDark).toBe(readableShade('#112233', '#0a0a0a'))
  })

  it('shows a stored dark accent that is the worked-out one as automatic, and nothing to save', async () => {
    const user = setup()
    open({ accent: '#112233', accentDark: readableShade('#112233', '#0a0a0a') })
    await screen.findByLabelText('Accent colour')
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled()
    await user.click(screen.getByRole('button', { name: /More options/ }))
    expect(screen.getByLabelText('Dark accent')).toHaveValue('')
  })

  it('refuses an accent that is not a colour, on its field', async () => {
    const user = setup()
    open()
    const accent = await screen.findByLabelText('Accent colour')
    await user.clear(accent)
    await user.type(accent, 'blue')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('Use a colour like #0a66c2.')
    expect(accent).toHaveAttribute('aria-invalid', 'true')
    expect(updateBrand).not.toHaveBeenCalled()
  })

  it('refuses a logo that is not SVG or PNG before it is taken', async () => {
    open({}, 'logo')
    const logo = await screen.findByRole('group', { name: 'Logo' })
    const input = logo.querySelector('input[type=file]')
    if (input === null) throw new Error('no file input')
    fireEvent.change(input, { target: { files: [new File(['x'], 'logo.gif', { type: 'image/gif' })] } })
    expect(await within(logo).findByRole('alert')).toHaveTextContent('Choose an SVG or PNG file.')
  })

  it('removes a stored logo on Save, and Undo takes the removal back', async () => {
    const user = setup()
    open({ logoUrl: '/brand/logo.svg' }, 'logo')
    await user.click(await screen.findByRole('button', { name: 'Remove light logo' }))
    expect(screen.getByText('Removed')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Undo light logo change' }))
    expect(screen.queryByText('Removed')).not.toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Remove light logo' }))
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(sent().removeLogo).toBe(true))
  })

  it('a look sets the page tones of both modes and keeps the selection colour', async () => {
    const user = setup()
    open({ surfacesLight: { highlight: '#e4572e' } })
    await user.click(await screen.findByRole('radio', { name: 'Warm' }))
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(updateBrand).toHaveBeenCalled())
    expect(sent().surfacesLight).toEqual({ ...lookColours('warm', 'light', '#0a66c2'), highlight: '#e4572e' })
    expect(sent().surfaces).toMatchObject(lookColours('warm', 'dark', '#0a66c2'))
  })

  it('asks before a look replaces colours of the admin’s own, and Cancel keeps them', async () => {
    const user = setup()
    open({ surfacesLight: { background: '#ffeedd' } })
    expect(await screen.findByRole('radio', { name: 'Custom' })).toBeChecked()
    expect(screen.getByRole('table', { name: 'Custom colours' })).toBeInTheDocument()
    await user.click(screen.getByRole('radio', { name: 'Neutral' }))
    const dialog = await screen.findByRole('alertdialog')
    expect(dialog).toHaveTextContent('Replace 1 custom colours?')
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }))
    expect(screen.getByRole('radio', { name: 'Custom' })).toBeChecked()
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled()
  })

  it('counts on More options what in it is set, closed until opened', async () => {
    open({ logoDarkUrl: '/brand/logo-dark.svg', faviconUrl: '/brand/favicon.svg' }, 'logo')
    const toggle = await screen.findByRole('button', { name: /More options/ })
    expect(toggle).toHaveTextContent('More options2 set')
    expect(toggle).toHaveAttribute('aria-expanded', 'false')
  })
})
