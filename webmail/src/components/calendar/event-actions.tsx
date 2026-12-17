/**
 * The calendar's right-click menus: on an event, and on an empty time or day. Every action makes the
 * call the editor makes, asks the editor's questions (this event or all, delete or not), and is
 * shown disabled with the editor's reason where the event can't be changed.
 */
import { useState, type ReactNode } from 'react'
import {
  CalendarCheckIcon,
  CalendarPlusIcon,
  CalendarXIcon,
  CircleHelpIcon,
  CopyIcon,
  EyeIcon,
  FolderInputIcon,
  PaletteIcon,
  PlusIcon,
  Trash2Icon,
} from 'lucide-react'
import type { AttendeeStatus, Calendar, CalendarEventInput, EventColor, EventScope } from '@eigenpost/api/types'
import { useNotify } from '@eigenpost/ui/lib/notify'
import type { MenuAction } from '@/components/action-menu'
import { ownerOf, useCalendar, type EditorRequest } from '@/context/calendar-context'
import { t, useT } from '@/i18n'
import { ApiError, answerEvent, createEvent, deleteEvent, updateEvent } from '@/lib/api'
import { addDays, startOfDay, type SourceEvent } from '@/lib/calendar-dates'
import { lastTarget, useCreateReason, useNewEventTargets } from './calendar-hooks'
import { SWATCHES } from './colours'
import { DeleteQuestion, ScopeQuestion } from './event-questions'

/** The body that writes `event` back as it is; a change spreads its own fields over it. */
export function eventInput(event: SourceEvent): CalendarEventInput {
  return {
    calendarId: event.calendarId,
    title: event.title,
    start: event.start,
    end: event.end,
    allDay: event.allDay,
    timeZone: event.timeZone,
    location: event.location,
    color: event.color,
    notes: event.notes,
    reminderMinutes: event.reminderMinutes,
    repeat: event.repeat,
    attendees: event.attendees.map((attendee) => ({ address: attendee.address, name: attendee.name })),
  }
}

/** The occurrences an answer to "this event or all" covers. */
export function scopeFor(event: SourceEvent, answer: 'this' | 'all'): EventScope {
  return answer === 'this' && event.occurrence !== null ? { scope: 'this', occurrence: event.occurrence } : { scope: 'all' }
}

/** Runs a change made outside the editor; a failure is told in a notice, and the views load again
 * either way, so they show what the server holds. */
export function useEventWrite(): (write: () => Promise<unknown>) => Promise<void> {
  const translate = useT()
  const notify = useNotify()
  const { eventsChanged } = useCalendar()
  return async (write) => {
    try {
      await write()
    } catch (err) {
      if (err instanceof ApiError && err.code === 'event_changed') {
        notify({ tone: 'warning', text: translate('calendar.editor.changedElsewhere') })
      } else {
        notify({ tone: 'danger', text: err instanceof Error ? err.message : String(err) })
      }
    } finally {
      eventsChanged()
    }
  }
}

export interface EventMenuState {
  /** Why the event can't be changed here (the editor's), or undefined. */
  readOnly: string | undefined
  /** The other calendars of the event's account that take events. */
  moveTargets: Calendar[]
  /** Why no copy can be made, or undefined. */
  duplicate: string | undefined
}

export interface EventMenuHandlers {
  open: () => void
  duplicate: () => void
  recolour: (color: EventColor) => void
  move: (calendarId: string) => void
  /** The account's answer to an event it is invited to, for the whole series. */
  answer: (answer: Answer) => void
  remove: () => void
}

type Answer = Exclude<AttendeeStatus, 'needs_action'>

const ANSWERS = [
  { value: 'accepted', label: 'calendar.invitation.accept', icon: <CalendarCheckIcon /> },
  { value: 'tentative', label: 'calendar.invitation.maybe', icon: <CircleHelpIcon /> },
  { value: 'declined', label: 'calendar.invitation.decline', icon: <CalendarXIcon /> },
] as const

function unavailable(reason: string | undefined): Pick<MenuAction, 'disabled' | 'unavailableReason'> {
  return reason === undefined ? {} : { disabled: true, unavailableReason: reason }
}

export function eventMenuGroups(event: SourceEvent, state: EventMenuState, on: EventMenuHandlers): MenuAction[][] {
  // As in the editor: moving to another calendar takes the whole series, which "This event" can't.
  const moveReason =
    state.readOnly ??
    (event.occurrence !== null
      ? t('calendar.menu.moveRepeating')
      : state.moveTargets.length === 0
        ? t('calendar.menu.noOtherCalendar')
        : undefined)
  return [
    [
      { id: 'open', label: t('calendar.menu.open'), icon: <EyeIcon />, run: on.open },
      { id: 'duplicate', label: t('calendar.menu.duplicate'), icon: <CopyIcon />, run: on.duplicate, ...unavailable(state.duplicate) },
    ],
    [
      {
        id: 'colour',
        label: t('calendar.editor.colour'),
        icon: <PaletteIcon />,
        run: () => {},
        ...unavailable(state.readOnly),
        submenu: SWATCHES.map((swatch) => ({
          id: `colour:${swatch.name}`,
          label: t(swatch.label),
          icon: <span aria-hidden="true" className="size-3 shrink-0 rounded-full" style={{ backgroundColor: swatch.colour }} />,
          run: () => on.recolour(swatch.name),
        })),
      },
      {
        id: 'move',
        label: t('calendar.menu.moveTo'),
        icon: <FolderInputIcon />,
        run: () => {},
        ...unavailable(moveReason),
        submenu: state.moveTargets.map((calendar) => ({
          id: `move:${calendar.id}`,
          label: calendar.name,
          run: () => on.move(calendar.id),
        })),
      },
    ],
    // Only on an event the account is a guest of: there is nothing to answer on any other.
    ...(event.invited === null
      ? []
      : [
          ANSWERS.map(({ value, label, icon }) => ({
            id: `answer:${value}`,
            label: t(label),
            icon,
            checked: event.invited?.answer === value,
            // The answer already given is not sent again.
            run: event.invited?.answer === value ? () => {} : () => on.answer(value),
            ...unavailable(state.readOnly),
          })),
        ]),
    [
      {
        id: 'delete',
        label: t('calendar.editor.delete'),
        icon: <Trash2Icon />,
        run: on.remove,
        destructive: true,
        ...unavailable(state.readOnly),
      },
    ],
  ]
}

/** An empty time's or day's menu: a new event there, timed at `time` or all day on `day`. */
export function slotMenuGroups(
  day: Date,
  time: { start: Date; end: Date },
  createReason: string | undefined,
  openEditor: (request: EditorRequest) => void,
): MenuAction[][] {
  const first = startOfDay(day)
  return [
    [
      {
        id: 'newHere',
        label: t('calendar.menu.newHere'),
        icon: <PlusIcon />,
        run: () => openEditor({ kind: 'new', ...time, allDay: false }),
        ...unavailable(createReason),
      },
      {
        id: 'newAllDay',
        label: t('calendar.menu.newAllDay'),
        icon: <CalendarPlusIcon />,
        run: () => openEditor({ kind: 'new', start: first, end: addDays(first, 1), allDay: true }),
        ...unavailable(createReason),
      },
    ],
  ]
}

/** The empty-slot menu's groups, for a view. */
export function useSlotMenu(): (day: Date, time: { start: Date; end: Date }) => MenuAction[][] {
  const { openEditor } = useCalendar()
  const createReason = useCreateReason()
  return (day, time) => slotMenuGroups(day, time, createReason, openEditor)
}

type Asking = { op: 'save'; event: SourceEvent; change: Partial<CalendarEventInput> } | { op: 'delete'; event: SourceEvent }

/** An event's menu for a view, and the questions it asks, which the view renders once. */
export function useEventMenu(): { groupsFor: (event: SourceEvent) => MenuAction[][]; dialogs: ReactNode } {
  const translate = useT()
  const { sources, calendarOf, openEditor } = useCalendar()
  const write = useEventWrite()
  const targets = useNewEventTargets()
  const [asking, setAsking] = useState<Asking | null>(null)
  const [deleting, setDeleting] = useState<SourceEvent | null>(null)

  const ownerOfEvent = (event: SourceEvent) => ownerOf({ kind: event.sourceKind, id: event.sourceId })
  const save = (event: SourceEvent, change: Partial<CalendarEventInput>, answer: 'this' | 'all') =>
    void write(() => updateEvent(ownerOfEvent(event), event.eventId, { ...eventInput(event), ...change, etag: event.etag }, scopeFor(event, answer)))
  const remove = (event: SourceEvent, answer: 'this' | 'all') =>
    void write(() => deleteEvent(ownerOfEvent(event), event.eventId, event.etag, scopeFor(event, answer)))
  const change = (event: SourceEvent, fields: Partial<CalendarEventInput>) => {
    if (event.occurrence !== null) setAsking({ op: 'save', event, change: fields })
    else save(event, fields, 'all')
  }

  const groupsFor = (event: SourceEvent): MenuAction[][] => {
    const calendar = calendarOf(event.sourceId, event.calendarId)
    const writable = event.sourceKind !== 'subscription' && !(calendar?.readOnly ?? false)
    const source = sources.find((entry) => entry.id === event.sourceId)
    const moveTargets = writable
      ? (source?.calendars ?? []).filter((entry) => !entry.readOnly && entry.id !== event.calendarId)
      : []
    // A copy stays in the event's calendar; one from a calendar that takes none goes where a new event would.
    const into = writable
      ? { kind: event.sourceKind, sourceId: event.sourceId, calendarId: event.calendarId }
      : lastTarget(targets)
    return eventMenuGroups(
      event,
      {
        readOnly: writable ? undefined : translate('calendar.editor.readOnly'),
        moveTargets,
        duplicate: into === undefined ? translate('calendar.sheet.unavailable') : undefined,
      },
      {
        open: () => openEditor({ kind: 'edit', event }),
        duplicate: () => {
          if (into === undefined) return
          // One event as shown: no guests, so copying mails no one, and no repeat of its own.
          const copy = { ...eventInput(event), calendarId: into.calendarId, repeat: null, attendees: [] }
          void write(() => createEvent(ownerOf({ kind: into.kind, id: into.sourceId }), copy))
        },
        recolour: (color) => change(event, { color }),
        move: (calendarId) => save(event, { calendarId }, 'all'),
        // Only a mail account's events are invited ones: answering is its mail.
        answer: (answer) => void write(() => answerEvent(event.sourceId, event.eventId, answer)),
        remove: () => {
          if (event.occurrence !== null) setAsking({ op: 'delete', event })
          else setDeleting(event)
        },
      },
    )
  }

  const dialogs = (
    <>
      <ScopeQuestion
        asking={asking?.op ?? null}
        onCancel={() => setAsking(null)}
        onAnswer={(answer) => {
          setAsking(null)
          if (asking?.op === 'save') save(asking.event, asking.change, answer)
          else if (asking?.op === 'delete') remove(asking.event, answer)
        }}
      />
      <DeleteQuestion
        open={deleting !== null}
        onCancel={() => setDeleting(null)}
        onConfirm={() => {
          setDeleting(null)
          if (deleting !== null) remove(deleting, 'all')
        }}
      />
    </>
  )

  return { groupsFor, dialogs }
}
