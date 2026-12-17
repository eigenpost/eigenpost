/** Add to calendar: reads the link, adds its file to the picked calendar, and offers the link when
 * it isn't a calendar. */
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { NotifyContext } from '@eigenpost/ui/lib/notify'
import { AddToCalendarDialog } from '@/components/calendar/add-to-calendar-dialog'
import { CalendarContext, type CalendarSource, type CalendarValue } from '@/context/calendar-context'
import { ApiError, importCalendar, readCalendarFile } from '@/lib/api'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return { ...actual, readCalendarFile: vi.fn(), importCalendar: vi.fn() }
})

const URL_SOURCE = { url: 'https://example.org/meeting/ics' }

const ALICE: CalendarSource = {
  kind: 'account',
  id: 'acct-1',
  name: 'alice@example.com',
  status: 'ready',
  reason: null,
  calendars: [{ id: 'cal-home', accountId: 'acct-1', name: 'Home', color: null, readOnly: false }],
  sync: null,
  phoneSetup: false,
  managed: null,
  link: null,
  subscription: null,
}

const notify = vi.fn(() => () => {})
const eventsChanged = vi.fn()

function renderDialog(sources: CalendarSource[] = [ALICE], onClose = vi.fn()) {
  const calendar: CalendarValue = {
    sources,
    extrasLoaded: true,
    unavailable: false,
    calendarOf: () => undefined,
    retrySource: vi.fn(),
    updateCalendars: vi.fn(),
    linkSaved: vi.fn(),
    subscriptionSaved: vi.fn(),
    sourceRemoved: vi.fn(),
    version: 0,
    eventCache: new Map(),
    eventsChanged,
    openEditor: vi.fn(),
  }
  render(
    <MemoryRouter>
      <NotifyContext.Provider value={notify}>
        <CalendarContext.Provider value={calendar}>
          <AddToCalendarDialog source={URL_SOURCE} onClose={onClose} />
        </CalendarContext.Provider>
      </NotifyContext.Provider>
    </MemoryRouter>,
  )
  return onClose
}

const ICS = 'BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nSUMMARY:Interview\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n'

beforeEach(() => {
  vi.clearAllMocks()
  vi.mocked(readCalendarFile).mockResolvedValue({
    events: [
      {
        title: 'Interview',
        start: '2026-12-17T15:00:00Z',
        end: '2026-12-17T16:00:00Z',
        allDay: false,
        timeZone: null,
        location: 'Room 2',
        repeats: true,
      },
    ],
    ics: ICS,
    more: 10,
  })
  vi.mocked(importCalendar).mockResolvedValue({ added: 1, updated: 0, failed: [] })
})

describe('AddToCalendarDialog', () => {
  it('reads the link and lists its events', async () => {
    renderDialog()
    expect(await screen.findByText('Interview')).toBeInTheDocument()
    expect(readCalendarFile).toHaveBeenCalledWith({ url: URL_SOURCE.url })
    expect(screen.getByText('Room 2')).toBeInTheDocument()
    expect(screen.getByText('Repeats')).toBeInTheDocument()
    expect(screen.getByText('+10 more')).toBeInTheDocument()
  })

  it('adds the file to the calendar and offers Open', async () => {
    const onClose = renderDialog()
    await screen.findByText('Interview')
    await userEvent.click(screen.getByRole('button', { name: 'Add' }))
    await waitFor(() => expect(onClose).toHaveBeenCalled())
    const [owner, calendarId, file] = vi.mocked(importCalendar).mock.calls[0]
    expect(owner).toBe('acct-1')
    expect(calendarId).toBe('cal-home')
    expect(await file.text()).toBe(ICS)
    expect(eventsChanged).toHaveBeenCalled()
    expect(notify).toHaveBeenCalledWith(
      expect.objectContaining({ tone: 'success', text: 'Added to calendar', action: expect.objectContaining({ label: 'Open' }) }),
    )
  })

  it('a link that is not a calendar offers Open link', async () => {
    vi.mocked(readCalendarFile).mockRejectedValue(new ApiError({ status: 422, code: 'not_a_calendar', message: 'not a calendar' }))
    const open = vi.spyOn(window, 'open').mockReturnValue(null)
    renderDialog()
    expect(await screen.findByText('Not a calendar file')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Add' })).not.toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'Open link' }))
    expect(open).toHaveBeenCalledWith(URL_SOURCE.url, '_blank', 'noopener,noreferrer')
    open.mockRestore()
  })

  it('without a writable calendar, Add is unavailable', async () => {
    renderDialog([{ ...ALICE, calendars: [{ ...ALICE.calendars[0], readOnly: true }] }])
    await screen.findByText('Interview')
    expect(screen.getByRole('button', { name: 'Add' })).toHaveAttribute('aria-disabled', 'true')
  })
})
