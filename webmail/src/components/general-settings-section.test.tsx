/** Settings → General: how the app looks and reads the time, then the app itself. */
import { fireEvent, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { GeneralSettingsSection } from '@/components/general-settings-section'
import type { Preferences } from '@/lib/preferences'
import { brand } from '@eigenpost/session/brand'
import { setLanguage } from '@/i18n'
import { renderWithPreferences } from '@/test-utils/settings'

// The device's mail store is IndexedDB, which the test DOM doesn't have.
vi.mock('@/lib/mail-cache/db', async () => {
  const actual = await vi.importActual<typeof import('@/lib/mail-cache/db')>('@/lib/mail-cache/db')
  return { ...actual, keepsMail: vi.fn(), setKeepsMail: vi.fn() }
})

vi.mock('@/lib/mail-cache/store', async () => {
  const actual = await vi.importActual<typeof import('@/lib/mail-cache/store')>('@/lib/mail-cache/store')
  return { ...actual, cacheSize: vi.fn(), emptyCache: vi.fn() }
})

import { keepsMail, setKeepsMail } from '@/lib/mail-cache/db'
import { cacheSize, emptyCache } from '@/lib/mail-cache/store'

function renderSection(preferences: Preferences = {}) {
  return renderWithPreferences(<GeneralSettingsSection />, preferences)
}

beforeEach(() => {
  vi.mocked(keepsMail).mockReset().mockReturnValue(true)
  vi.mocked(setKeepsMail).mockReset().mockResolvedValue(undefined)
  vi.mocked(cacheSize).mockReset().mockResolvedValue(2048)
  vi.mocked(emptyCache).mockReset().mockResolvedValue(undefined)
})

describe('GeneralSettingsSection', () => {
  it('describes Text size', () => {
    renderSection()
    expect(screen.getByRole('combobox', { name: 'Text size' })).toHaveAccessibleDescription(
      `Size of text across ${brand.name}. Emails keep their own sizes.`,
    )
  })

  it('shows 14:05 on each clock choice', async () => {
    const user = userEvent.setup()
    renderSection()
    const clock = screen.getByRole('combobox', { name: 'Clock' })
    expect(clock).toHaveTextContent(/^Automatic · (14:05|2:05\sPM)/u)

    await user.click(clock)
    const options = (await screen.findAllByRole('option')).map((option) => option.textContent)
    expect(options).toHaveLength(3)
    expect(options[1]).toMatch(/^12-hour · 2:05\sPM$/u)
    expect(options[2]).toBe('24-hour · 14:05')
  })

  it('shows "Aa" on each text size choice', async () => {
    const user = userEvent.setup()
    renderSection({ textSize: 'large' })
    const size = screen.getByRole('combobox', { name: 'Text size' })
    expect(size).toHaveTextContent('AaLarge')

    await user.click(size)
    expect((await screen.findAllByRole('option')).map((option) => option.textContent)).toEqual(['AaSmall', 'AaDefault', 'AaLarge'])
  })

  it('sets a choice', async () => {
    const user = userEvent.setup()
    const value = renderSection()
    fireEvent.click(within(screen.getByRole('group', { name: 'Theme' })).getByRole('button', { name: 'Dark' }))
    fireEvent.click(screen.getByRole('button', { name: 'Sunday' }))
    fireEvent.click(screen.getByRole('switch', { name: 'Keyboard shortcuts' }))
    await user.click(screen.getByRole('combobox', { name: 'Clock' }))
    await user.click(await screen.findByRole('option', { name: /^24-hour/ }))

    expect(value.setPreference).toHaveBeenCalledWith('theme', 'dark')
    expect(value.setPreference).toHaveBeenCalledWith('calendarWeekStart', 'sunday')
    expect(value.setPreference).toHaveBeenCalledWith('shortcuts', false)
    await waitFor(() => expect(value.setPreference).toHaveBeenCalledWith('clock', '24h'))
  })
})

describe('Language', () => {
  afterEach(async () => {
    await setLanguage('en')
  })

  const NAMES = [
    ['en', 'English'],
    ['ar', 'العربية'],
    ['de', 'Deutsch'],
    ['es', 'Español'],
    ['fr', 'Français'],
    ['it', 'Italiano'],
    ['ja', '日本語'],
    ['ko', '한국어'],
    ['pl', 'Polski'],
    ['pt-BR', 'Português (Brasil)'],
    ['ru', 'Русский'],
    ['tr', 'Türkçe'],
    ['zh-Hans', '简体中文'],
  ]

  it('lists every language by its own name and in its own language, with no Default', async () => {
    const user = userEvent.setup()
    renderSection()
    await user.click(screen.getByRole('combobox', { name: 'Language' }))

    const options = await screen.findAllByRole('option')
    // Each name carries its language, so a screen reader says it in that language.
    expect(options.map((option) => [option.querySelector('[lang]')?.getAttribute('lang'), option.textContent])).toEqual(NAMES)
  })

  it('shows the language in use without a preference', () => {
    renderSection()
    expect(screen.getByRole('combobox', { name: 'Language' })).toHaveTextContent('English')
  })

  it('shows another language in use by its own name', async () => {
    await setLanguage('de')
    renderSection()
    const select = screen.getByRole('combobox', { name: 'Sprache' })
    expect(select).toHaveTextContent('Deutsch')
    expect(within(select).getByText('Deutsch')).toHaveAttribute('lang', 'de')
  })

  it('shows the chosen language', () => {
    renderSection({ language: 'ja' })
    expect(screen.getByRole('combobox', { name: 'Language' })).toHaveTextContent('日本語')
  })

  it('saves the choice', async () => {
    const user = userEvent.setup()
    const value = renderSection()
    await user.click(screen.getByRole('combobox', { name: 'Language' }))
    await user.click(await screen.findByRole('option', { name: 'Deutsch' }))

    await waitFor(() => expect(value.setPreference).toHaveBeenCalledWith('language', 'de'))
  })
})

describe('Offline storage', () => {
  const keepSwitch = () => screen.getByRole('switch', { name: 'Offline storage' })
  const removeMail = () => screen.queryByRole('button', { name: 'Remove mail' })

  it('describes itself, and shows the switch on, the size and Remove mail', async () => {
    renderSection()
    expect(keepSwitch()).toHaveAccessibleDescription('Mail kept on this device so it opens faster. Removed when you sign out.')
    expect(keepSwitch()).toBeChecked()
    expect(await screen.findByText(/kB on this device$/)).toBeInTheDocument()
    expect(removeMail()).toBeEnabled()
  })

  it('Remove mail empties with no confirm and shows the new size', async () => {
    const user = userEvent.setup()
    renderSection()
    await screen.findByText(/kB on this device$/)
    vi.mocked(cacheSize).mockResolvedValue(0)
    await user.click(screen.getByRole('button', { name: 'Remove mail' }))
    expect(emptyCache).toHaveBeenCalledTimes(1)
    await waitFor(() => expect(removeMail()).toBeDisabled())
  })

  it('turning it off hides the size and Remove mail; on brings them back', async () => {
    const user = userEvent.setup()
    renderSection()
    await screen.findByText(/kB on this device$/)

    vi.mocked(cacheSize).mockResolvedValue(0)
    await user.click(keepSwitch())
    expect(setKeepsMail).toHaveBeenLastCalledWith(false)
    expect(keepSwitch()).not.toBeChecked()
    expect(removeMail()).not.toBeInTheDocument()
    expect(screen.queryByText(/on this device$/)).not.toBeInTheDocument()

    await user.click(keepSwitch())
    expect(setKeepsMail).toHaveBeenLastCalledWith(true)
    expect(await screen.findByRole('button', { name: 'Remove mail' })).toBeInTheDocument()
  })

  it('turning it off removes the offline sign-in record', async () => {
    const user = userEvent.setup()
    localStorage.setItem(
      'eigenpost-offline-session',
      JSON.stringify({ userId: 'u1', isAdministrator: false, twoFactorEnabled: false, lastAnswerAt: '2026-11-20T10:00:00.000Z' }),
    )
    renderSection()
    await screen.findByText(/kB on this device$/)
    await user.click(keepSwitch())
    expect(localStorage.getItem('eigenpost-offline-session')).toBeNull()
  })

  it('opens off on a device that turned it off', () => {
    vi.mocked(keepsMail).mockReturnValue(false)
    renderSection()
    expect(keepSwitch()).not.toBeChecked()
    expect(removeMail()).not.toBeInTheDocument()
  })
})
