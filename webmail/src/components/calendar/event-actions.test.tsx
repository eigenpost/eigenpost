/** The calendar's right-click menus: what an event's and an empty slot's menus offer, and each view
 * opening its menu and making the editor's call. */
import type { ReactNode } from 'react'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { Calendar } from '@eigenpost/api/types'
import { NotifyContext } from '@eigenpost/ui/lib/notify'
import type { MenuAction } from '@/components/action-menu'
import { CalendarContext, type CalendarSource, type CalendarValue } from '@/context/calendar-context'
import { PreferencesContext, type PreferencesValue } from '@/context/preferences-context'
import { answerEvent, createEvent, deleteEvent, updateEvent } from '@/lib/api'
import { monthGrid, weekDays, type SourceEvent } from '@/lib/calendar-dates'
import { Agenda } from './agenda'
import { eventMenuGroups, slotMenuGroups, type EventMenuHandlers } from './event-actions'
import { MiniMonth } from './mini-month'
import { MonthView } from './month-view'
import { WeekView } from './week-view'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return { ...actual, createEvent: vi.fn(), updateEvent: vi.fn(), deleteEvent: vi.fn(), answerEvent: vi.fn() }
})

const HOME: Calendar = { id: 'cal-home', accountId: 'acct-1', name: 'Home', color: null, readOnly: false }
const WORK: Calendar = { id: 'cal-work', accountId: 'acct-1', name: 'Work', color: 'green', readOnly: false }

const ALICE: CalendarSource = {
  kind: 'account',
  id: 'acct-1',
  name: 'alice@example.com',
  status: 'ready',
  reason: null,
  calendars: [HOME, WORK],
  sync: null,
  phoneSetup: false,
  managed: null,
  link: null,
  subscription: null,
}

function event(overrides: Partial<SourceEvent> = {}): SourceEvent {
  return {
    sourceId: 'acct-1',
    sourceKind: 'account',
    calendarId: 'cal-work',
    eventId: 'ev-1',
    etag: '"a1"',
    occurrence: null,
    title: 'Team sync',
    start: new Date(2026, 4, 12, 9).toISOString(),
    end: new Date(2026, 4, 12, 10).toISOString(),
    allDay: false,
    timeZone: null,
    location: '',
    color: null,
    notes: '',
    reminderMinutes: 10,
    repeat: null,
    attendees: [{ address: 'bob@example.com', name: 'Bob', status: 'accepted' }],
    organizer: null,
    myStatus: null,
    invited: null,
    ...overrides,
  }
}

function handlers(): EventMenuHandlers {
  return { open: vi.fn(), duplicate: vi.fn(), recolour: vi.fn(), move: vi.fn(), answer: vi.fn(), remove: vi.fn() }
}

/** Label and the reason it can't run, per action, in groups. */
function shape(groups: MenuAction[][]) {
  return groups.map((group) => group.map((action) => [action.label, action.unavailableReason ?? null]))
}

describe('eventMenuGroups', () => {
  it('offers open, duplicate, colour, move and delete on a writable event', () => {
    const on = handlers()
    const groups = eventMenuGroups(event(), { readOnly: undefined, moveTargets: [HOME], duplicate: undefined }, on)
    expect(shape(groups)).toEqual([
      [
        ['Open', null],
        ['Duplicate', null],
      ],
      [
        ['Colour', null],
        ['Move to calendar', null],
      ],
      [['Delete…', null]],
    ])
    const all = groups.flat()
    expect(all.find((action) => action.id === 'delete')?.destructive).toBe(true)
    const colour = all.find((action) => action.id === 'colour')
    expect(colour?.submenu).toHaveLength(8)
    colour?.submenu?.find((entry) => entry.label === 'Green')?.run()
    expect(on.recolour).toHaveBeenCalledWith('green')
    const move = all.find((action) => action.id === 'move')
    expect(move?.submenu?.map((entry) => entry.label)).toEqual(['Home'])
    move?.submenu?.[0].run()
    expect(on.move).toHaveBeenCalledWith('cal-home')
  })

  it('shows a read-only event’s changes disabled with the editor’s reason', () => {
    const groups = eventMenuGroups(event(), { readOnly: 'The calendar is read-only', moveTargets: [], duplicate: undefined }, handlers())
    expect(shape(groups)).toEqual([
      [
        ['Open', null],
        ['Duplicate', null],
      ],
      [
        ['Colour', 'The calendar is read-only'],
        ['Move to calendar', 'The calendar is read-only'],
      ],
      [['Delete…', 'The calendar is read-only']],
    ])
  })

  it('says why an event can’t move', () => {
    const reasonOf = (target: SourceEvent, moveTargets: Calendar[]) =>
      eventMenuGroups(target, { readOnly: undefined, moveTargets, duplicate: undefined }, handlers())
        .flat()
        .find((action) => action.id === 'move')?.unavailableReason
    expect(reasonOf(event(), [])).toBe('No other calendar')
    expect(reasonOf(event({ occurrence: '2026-05-12T07:00:00Z' }), [HOME])).toBe('Not for repeating events')
  })
})

describe('the answer items', () => {
  const INVITED = {
    organizer: { address: 'bob@example.com', name: 'Bob' },
    myStatus: 'tentative' as const,
    invited: { answer: 'tentative' as const },
  }

  it('offers accept, maybe and decline on an invitation, the current answer checked', () => {
    const on = handlers()
    const groups = eventMenuGroups(event(INVITED), { readOnly: undefined, moveTargets: [HOME], duplicate: undefined }, on)
    const answers = groups[2]
    expect(answers.map((action) => [action.label, action.checked])).toEqual([
      ['Accept', false],
      ['Maybe', true],
      ['Decline', false],
    ])
    answers[0].run()
    expect(on.answer).toHaveBeenCalledWith('accepted')
    answers[1].run()
    expect(on.answer).toHaveBeenCalledTimes(1)
    expect(groups[3].map((action) => action.id)).toEqual(['delete'])
  })

  it('shows them disabled with the reason on a read-only calendar', () => {
    const groups = eventMenuGroups(event(INVITED), { readOnly: 'The calendar is read-only', moveTargets: [], duplicate: undefined }, handlers())
    expect(shape([groups[2]])).toEqual([
      [
        ['Accept', 'The calendar is read-only'],
        ['Maybe', 'The calendar is read-only'],
        ['Decline', 'The calendar is read-only'],
      ],
    ])
  })

  it('has none on an event the account isn’t invited to', () => {
    const ids = eventMenuGroups(event(), { readOnly: undefined, moveTargets: [], duplicate: undefined }, handlers())
      .flat()
      .map((action) => action.id)
    expect(ids.some((id) => id.startsWith('answer:'))).toBe(false)
  })

  it('answers from a view’s menu, for the whole series', async () => {
    const calendar = renderView(
      <MonthView
        month={NOW}
        days={monthGrid(NOW, 1)}
        events={[event({ ...INVITED, occurrence: '2026-05-12T07:00:00Z', repeat: { freq: 'weekly', interval: 1 } })]}
        now={NOW}
        onOpenDay={vi.fn()}
      />,
    )
    fireEvent.contextMenu(screen.getByRole('button', { name: /Team sync/ }))
    expect(await screen.findByRole('menuitemradio', { name: 'Maybe' })).toHaveAttribute('aria-checked', 'true')
    fireEvent.click(screen.getByRole('menuitemradio', { name: 'Decline' }))
    await waitFor(() => expect(answerEvent).toHaveBeenCalledWith('acct-1', 'ev-1', 'declined'))
    await waitFor(() => expect(calendar.eventsChanged).toHaveBeenCalled())
  })
})

describe('slotMenuGroups', () => {
  it('opens the editor on the slot, timed or all day', () => {
    const openEditor = vi.fn()
    const day = new Date(2026, 4, 12, 14, 30)
    const time = { start: new Date(2026, 4, 12, 14, 30), end: new Date(2026, 4, 12, 15, 30) }
    const [[here, allDay]] = slotMenuGroups(day, time, undefined, openEditor)
    here.run()
    expect(openEditor).toHaveBeenLastCalledWith({ kind: 'new', ...time, allDay: false })
    allDay.run()
    expect(openEditor).toHaveBeenLastCalledWith({ kind: 'new', start: new Date(2026, 4, 12), end: new Date(2026, 4, 13), allDay: true })
  })

  it('shows both disabled with the reason when no calendar takes events', () => {
    expect(shape(slotMenuGroups(new Date(), { start: new Date(), end: new Date() }, 'Needs a mail server with calendars', vi.fn()))).toEqual([
      [
        ['New event here', 'Needs a mail server with calendars'],
        ['New all-day event', 'Needs a mail server with calendars'],
      ],
    ])
  })
})

function renderView(view: ReactNode) {
  const calendar: CalendarValue = {
    sources: [ALICE],
    extrasLoaded: true,
    unavailable: false,
    calendarOf: (sourceId, calendarId) => (sourceId === 'acct-1' ? ALICE.calendars.find((entry) => entry.id === calendarId) : undefined),
    retrySource: vi.fn(),
    updateCalendars: vi.fn(),
    linkSaved: vi.fn(),
    subscriptionSaved: vi.fn(),
    sourceRemoved: vi.fn(),
    version: 0,
    eventCache: new Map(),
    eventsChanged: vi.fn(),
    openEditor: vi.fn(),
  }
  const prefs: PreferencesValue = {
    preferences: {},
    setPreference: vi.fn(),
    resetLayout: vi.fn(),
    setFolderOrder: vi.fn(),
    setNotifyFolders: vi.fn(),
    setSavedSearches: vi.fn(),
  }
  render(
    <NotifyContext value={vi.fn(() => () => {})}>
      <PreferencesContext value={prefs}>
        <CalendarContext value={calendar}>{view}</CalendarContext>
      </PreferencesContext>
    </NotifyContext>,
  )
  return calendar
}

const NOW = new Date(2026, 4, 11, 8)

beforeEach(() => {
  vi.mocked(createEvent).mockReset().mockResolvedValue(event())
  vi.mocked(updateEvent).mockReset().mockResolvedValue(event())
  vi.mocked(deleteEvent).mockReset().mockResolvedValue()
  vi.mocked(answerEvent).mockReset().mockResolvedValue(event())
})

describe('the views’ event menus', () => {
  it('week: deletes an event after the editor’s confirmation', async () => {
    const calendar = renderView(<WeekView days={weekDays(NOW, 1)} events={[event()]} now={NOW} onMove={vi.fn()} onCreate={vi.fn()} />)
    fireEvent.contextMenu(screen.getByRole('button', { name: /Team sync/ }))
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Delete…' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Delete' }))
    await waitFor(() => expect(deleteEvent).toHaveBeenCalledWith('acct-1', 'ev-1', '"a1"', { scope: 'all' }))
    await waitFor(() => expect(calendar.eventsChanged).toHaveBeenCalled())
  })

  it('month: duplicates an event into its calendar, without its guests', async () => {
    renderView(<MonthView month={NOW} days={monthGrid(NOW, 1)} events={[event()]} now={NOW} onOpenDay={vi.fn()} />)
    fireEvent.contextMenu(screen.getByRole('button', { name: /Team sync/ }))
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Duplicate' }))
    await waitFor(() =>
      expect(createEvent).toHaveBeenCalledWith(
        'acct-1',
        expect.objectContaining({ calendarId: 'cal-work', title: 'Team sync', attendees: [], repeat: null }),
      ),
    )
  })

  it('agenda: asks this event or all before deleting a repeating one', async () => {
    const repeating = event({ occurrence: '2026-05-12T07:00:00Z', repeat: { freq: 'weekly', interval: 1 } })
    renderView(
      <Agenda
        day={new Date(2026, 4, 12)}
        now={NOW}
        data={{ events: [repeating], loading: false, failed: [], retry: vi.fn() }}
        canCreate={undefined}
        onNew={vi.fn()}
      />,
    )
    fireEvent.contextMenu(screen.getByRole('button', { name: /Team sync/ }))
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Delete…' }))
    fireEvent.click(await screen.findByRole('button', { name: 'This event' }))
    await waitFor(() =>
      expect(deleteEvent).toHaveBeenCalledWith('acct-1', 'ev-1', '"a1"', { scope: 'this', occurrence: '2026-05-12T07:00:00Z' }),
    )
  })
})

describe('the empty days’ menus', () => {
  it('mini month: a day’s menu makes an all-day event on it', async () => {
    const calendar = renderView(
      <MiniMonth month={NOW} onMonthChange={vi.fn()} selected={NOW} onSelect={vi.fn()} eventDays={new Map()} firstDay={1} />,
    )
    fireEvent.contextMenu(document.querySelector('[data-day="2026-05-14"]') as HTMLElement)
    fireEvent.click(await screen.findByRole('menuitem', { name: 'New all-day event' }))
    expect(calendar.openEditor).toHaveBeenCalledWith({ kind: 'new', start: new Date(2026, 4, 14), end: new Date(2026, 4, 15), allDay: true })
  })

  it('panel agenda: the empty space’s menu makes an event on the chosen day at the usual time', async () => {
    const calendar = renderView(
      <Agenda
        day={new Date(2026, 4, 12)}
        now={NOW}
        data={{ events: [], loading: false, failed: [], retry: vi.fn() }}
        canCreate={undefined}
        onNew={vi.fn()}
      />,
    )
    fireEvent.contextMenu(screen.getByText('No events'))
    fireEvent.click(await screen.findByRole('menuitem', { name: 'New event here' }))
    expect(calendar.openEditor).toHaveBeenCalledWith({
      kind: 'new',
      start: new Date(2026, 4, 12, 9),
      end: new Date(2026, 4, 12, 10),
      allDay: false,
    })
  })

  it('week: arrow keys move the keyboard’s slot, and the menu key offers a new event there', async () => {
    const calendar = renderView(<WeekView days={weekDays(NOW, 1)} events={[]} now={NOW} onMove={vi.fn()} onCreate={vi.fn()} />)
    const slot = screen.getByRole('button', { name: /^New event at/ })
    fireEvent.keyDown(slot, { key: 'ArrowDown' })
    fireEvent.keyDown(slot, { key: 'ArrowRight' })
    fireEvent.contextMenu(slot)
    fireEvent.click(await screen.findByRole('menuitem', { name: 'New event here' }))
    expect(calendar.openEditor).toHaveBeenCalledWith({
      kind: 'new',
      start: new Date(2026, 4, 12, 9, 30),
      end: new Date(2026, 4, 12, 10, 30),
      allDay: false,
    })
  })
})
