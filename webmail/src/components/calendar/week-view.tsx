/**
 * Seven days by the hour. All-day events sit in a strip above the hours; timed ones are blocks in
 * their calendar's tint, side by side where they overlap. A block drags to move (in quarter hours,
 * to another day too) and its bottom edge to resize; a drag on empty space makes a new event there.
 * Clicking a block opens it in the editor, which is also the keyboard's way to move it. A block, a
 * free time and an all-day cell each have a right-click menu. The keyboard reaches free times through
 * one slot that arrow keys move: Enter makes an event there, the menu key opens the free time's menu.
 */
import { useLayoutEffect, useRef, useState, type KeyboardEvent, type PointerEvent as ReactPointerEvent } from 'react'
import { cn } from '@eigenpost/ui/lib/utils'
import { ActionMenu, type MenuAction } from '@/components/action-menu'
import { useCalendar } from '@/context/calendar-context'
import { useClock } from '@/hooks/use-clock'
import { useT } from '@/i18n'
import {
  atMinutes,
  eventEnd,
  eventStart,
  minutesInto,
  occurrenceKey,
  occursOn,
  placeDay,
  sameDay,
  startOfDay,
  type SourceEvent,
} from '@/lib/calendar-dates'
import { formatDayNumber, formatFullDay, formatHour, formatTime, formatWeekdayShort } from '@/lib/calendar-format'
import { tint } from './colours'
import { NEW_EVENT_MINUTES, newEventTimes, useEventColour } from './calendar-hooks'
import { useEventMenu, useSlotMenu } from './event-actions'

/** One hour's height, px. */
const HOUR = 48
const SNAP = 15
const DAY_MINUTES = 24 * 60
/** How far the pointer moves before a press becomes a drag, px. */
const DRAG_FROM = 4
/** The keyboard's slot moves by half hours, as the lines are drawn. */
const KEY_STEP = 30

type Drag =
  | { kind: 'move'; event: SourceEvent; grab: number; length: number; day: number; start: number; x: number; y: number; moved: boolean }
  | { kind: 'resize'; event: SourceEvent; day: number; start: number; end: number; moved: boolean }
  | { kind: 'create'; day: number; from: number; start: number; end: number; x: number; y: number; moved: boolean }

const snap = (minutes: number) => Math.round(minutes / SNAP) * SNAP

export function WeekView({
  days,
  events,
  now,
  onMove,
  onCreate,
}: {
  days: Date[]
  events: SourceEvent[]
  now: Date
  onMove: (event: SourceEvent, start: Date, end: Date) => void
  onCreate: (start: Date, end: Date) => void
}) {
  const t = useT()
  const clock = useClock()
  const { calendarOf, openEditor } = useCalendar()
  const scrollerRef = useRef<HTMLDivElement>(null)
  const slotRef = useRef<HTMLButtonElement>(null)
  const columnsRef = useRef<HTMLDivElement>(null)
  const [drag, setDrag] = useState<Drag | null>(null)
  // The free time last pressed, which the hours' menu offers a new event at.
  const [slot, setSlot] = useState<{ day: number; minutes: number } | null>(null)
  const menu = useEventMenu()
  const slotGroups = useSlotMenu()
  const todayIndex = days.findIndex((day) => sameDay(day, now))
  const firstDay = days[0]?.getTime() ?? 0

  // Opens at 07:00, or at the hour now when that is later and the week holds today.
  useLayoutEffect(() => {
    const scroller = scrollerRef.current
    if (scroller === null) return
    const hour = todayIndex === -1 ? 7 : Math.max(7, new Date().getHours() - 1)
    scroller.scrollTop = hour * HOUR
    // Only when the week changes, not as the clock moves on.
  }, [firstDay, todayIndex])

  const colourOf = useEventColour()
  const eventMinutes = Math.min(NEW_EVENT_MINUTES, DAY_MINUTES)
  const writable = (event: SourceEvent) => !(calendarOf(event.sourceId, event.calendarId)?.readOnly ?? true)

  /** The day column and the minute of the day under the pointer. */
  function at(clientX: number, clientY: number): { day: number; minutes: number } {
    const rect = columnsRef.current?.getBoundingClientRect()
    if (rect === undefined) return { day: 0, minutes: 0 }
    const rtl = getComputedStyle(columnsRef.current as HTMLElement).direction === 'rtl'
    const along = rtl ? rect.right - clientX : clientX - rect.left
    const day = Math.max(0, Math.min(6, Math.floor((along / rect.width) * 7)))
    const minutes = Math.max(0, Math.min(DAY_MINUTES, ((clientY - rect.top) / HOUR) * 60))
    return { day, minutes }
  }

  function startMove(event: SourceEvent, pointer: ReactPointerEvent, day: number) {
    if (pointer.button !== 0) return
    pointer.stopPropagation()
    if (!writable(event)) return
    columnsRef.current?.setPointerCapture(pointer.pointerId)
    const start = minutesInto(eventStart(event), days[day])
    const length = Math.max(SNAP, (eventEnd(event).getTime() - eventStart(event).getTime()) / 60_000)
    const here = at(pointer.clientX, pointer.clientY)
    setDrag({ kind: 'move', event, grab: here.minutes - start, length, day, start, x: pointer.clientX, y: pointer.clientY, moved: false })
  }

  function startResize(event: SourceEvent, pointer: ReactPointerEvent, day: number) {
    if (pointer.button !== 0) return
    pointer.stopPropagation()
    pointer.preventDefault()
    columnsRef.current?.setPointerCapture(pointer.pointerId)
    const start = minutesInto(eventStart(event), days[day])
    const end = minutesInto(eventEnd(event), days[day])
    setDrag({ kind: 'resize', event, day, start, end, moved: false })
  }

  function onPointerDown(pointer: ReactPointerEvent<HTMLDivElement>) {
    const here = at(pointer.clientX, pointer.clientY)
    const from = Math.min(DAY_MINUTES - SNAP, Math.floor(here.minutes / SNAP) * SNAP)
    setSlot({ day: here.day, minutes: from })
    if (pointer.button !== 0 || drag !== null) return
    pointer.currentTarget.setPointerCapture(pointer.pointerId)
    setDrag({ kind: 'create', day: here.day, from, start: from, end: Math.min(from + eventMinutes, DAY_MINUTES), x: pointer.clientX, y: pointer.clientY, moved: false })
  }

  function onPointerMove(pointer: ReactPointerEvent<HTMLDivElement>) {
    if (drag === null) return
    const here = at(pointer.clientX, pointer.clientY)
    if (drag.kind === 'move') {
      const moved = drag.moved || Math.hypot(pointer.clientX - drag.x, pointer.clientY - drag.y) > DRAG_FROM
      const start = Math.max(0, Math.min(DAY_MINUTES - SNAP, snap(here.minutes - drag.grab)))
      setDrag({ ...drag, day: here.day, start, moved })
    } else if (drag.kind === 'resize') {
      setDrag({ ...drag, end: Math.max(drag.start + SNAP, Math.min(DAY_MINUTES, snap(here.minutes))), moved: true })
    } else {
      const moved = drag.moved || Math.hypot(pointer.clientX - drag.x, pointer.clientY - drag.y) > DRAG_FROM
      const point = snap(here.minutes)
      const start = Math.min(drag.from, point)
      const end = Math.max(drag.from + SNAP, point)
      setDrag({ ...drag, start, end: moved ? end : Math.min(drag.from + eventMinutes, DAY_MINUTES), moved })
    }
  }

  function onPointerUp() {
    const done = drag
    setDrag(null)
    if (done === null) return
    if (done.kind === 'move') {
      if (!done.moved) {
        openEditor({ kind: 'edit', event: done.event })
        return
      }
      const start = atMinutes(days[done.day], done.start)
      const end = new Date(start.getTime() + done.length * 60_000)
      if (start.getTime() !== eventStart(done.event).getTime()) onMove(done.event, start, end)
    } else if (done.kind === 'resize') {
      const end = atMinutes(days[done.day], done.end)
      if (end.getTime() !== eventEnd(done.event).getTime()) onMove(done.event, eventStart(done.event), end)
    } else {
      onCreate(atMinutes(days[done.day], done.start), atMinutes(days[done.day], done.end))
    }
  }

  // Keep the keyboard's slot in sight as it moves.
  useLayoutEffect(() => {
    if (slotRef.current !== null && document.activeElement === slotRef.current) slotRef.current.scrollIntoView({ block: 'nearest' })
  }, [slot])

  // Before any press: today's column when the week holds it, at 09:00.
  const slotIndex = slot?.day ?? Math.max(todayIndex, 0)
  const slotMinutes = slot?.minutes ?? 9 * 60
  const slotDay = days[slotIndex] ?? days[0]
  const slotStart = atMinutes(slotDay, slotMinutes)

  function onSlotKey(key: KeyboardEvent<HTMLButtonElement>) {
    const rtl = getComputedStyle(key.currentTarget).direction === 'rtl'
    const across: Record<string, number> = { ArrowLeft: rtl ? 1 : -1, ArrowRight: rtl ? -1 : 1 }
    const down: Record<string, number> = { ArrowUp: -KEY_STEP, ArrowDown: KEY_STEP }
    if (key.key in across) setSlot({ day: Math.max(0, Math.min(6, slotIndex + across[key.key])), minutes: slotMinutes })
    else if (key.key in down) setSlot({ day: slotIndex, minutes: Math.max(0, Math.min(DAY_MINUTES - KEY_STEP, slotMinutes + down[key.key])) })
    else return
    key.preventDefault()
  }

  const hoursMenu = slotGroups(slotDay, { start: slotStart, end: new Date(slotStart.getTime() + eventMinutes * 60_000) })
  // A press that opened a menu (a long touch) is not also a drag or a click.
  const dropDrag = () => setDrag(null)

  const allDay = events.filter((event) => event.allDay || eventEnd(event).getTime() - eventStart(event).getTime() >= DAY_MINUTES * 60_000)
  const timed = events.filter((event) => !allDay.includes(event))
  const nowTop = (minutesInto(now, startOfDay(now)) / 60) * HOUR

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      {/* Day headings and the all-day strip, over the scrolling hours. */}
      <div className="grid shrink-0 grid-cols-[3.5rem_repeat(7,minmax(0,1fr))] border-b overflow-y-hidden [scrollbar-gutter:stable]">
        <div />
        {days.map((day, index) => (
          <div
            key={day.getTime()}
            className={cn(
              'flex items-baseline justify-center gap-1.5 py-2 text-sm',
              index === todayIndex ? 'font-medium text-brand-text' : 'text-muted-foreground',
            )}
          >
            <abbr title={formatFullDay(day)} className="no-underline">
              {formatWeekdayShort(day)}
            </abbr>
            <span className={cn('tabular-nums', index === todayIndex ? '' : 'text-foreground')}>{formatDayNumber(day)}</span>
          </div>
        ))}
        <div className="flex items-start justify-end pe-2 pt-1 text-xs text-muted-foreground">{t('calendar.allDay')}</div>
        {days.map((day) => (
          <ActionMenu key={`all-${day.getTime()}`} groups={slotGroups(day, newEventTimes(day, now, eventMinutes))}>
            <div className="flex min-h-8 flex-col gap-0.5 border-s px-0.5 py-1">
              {allDay
                .filter((event) => occursOn(event, day))
                .map((event) => (
                  <ActionMenu key={occurrenceKey(event)} groups={menu.groupsFor(event)}>
                    <button
                      type="button"
                      onClick={() => openEditor({ kind: 'edit', event })}
                      className="flex min-w-0 items-center gap-1.5 rounded-md py-0.5 pe-1.5 text-start text-xs font-medium outline-none hover:brightness-95 focus-visible:ring-2 focus-visible:ring-ring"
                      style={{ backgroundColor: tint(colourOf(event)) }}
                    >
                      <span aria-hidden="true" className="w-[3px] self-stretch rounded-full" style={{ backgroundColor: colourOf(event) }} />
                      <span dir="auto" className="truncate bidi-start">
                        {event.title || t('calendar.event.untitled')}
                      </span>
                    </button>
                  </ActionMenu>
                ))}
            </div>
          </ActionMenu>
        ))}
      </div>
      <div ref={scrollerRef} className="min-h-0 flex-1 overflow-y-auto [scrollbar-gutter:stable]">
        <div className="grid grid-cols-[3.5rem_minmax(0,1fr)]" style={{ height: 24 * HOUR }}>
          <div aria-hidden="true" className="relative">
            {Array.from({ length: 23 }, (_, i) => i + 1).map((hour) => (
              <span
                key={hour}
                className="absolute end-2 -translate-y-1/2 text-xs text-muted-foreground tabular-nums"
                style={{ top: hour * HOUR }}
              >
                {formatHour(hour, clock)}
              </span>
            ))}
          </div>
          <ActionMenu groups={hoursMenu} onOpen={dropDrag}>
            <div
              ref={columnsRef}
              className="relative grid touch-none grid-cols-7 select-none"
              onPointerDown={onPointerDown}
              onPointerMove={onPointerMove}
              onPointerUp={onPointerUp}
              onPointerCancel={() => setDrag(null)}
            >
              <button
                ref={slotRef}
                type="button"
                aria-label={t('calendar.week.newAt', { day: formatFullDay(slotDay), time: formatTime(slotStart, clock) })}
                onKeyDown={onSlotKey}
                onClick={() => onCreate(slotStart, new Date(slotStart.getTime() + eventMinutes * 60_000))}
                // Only the keyboard's: the pointer presses the free time beneath it.
                className="pointer-events-none absolute z-20 rounded-md border-2 border-ring bg-muted/60 opacity-0 outline-none focus-visible:opacity-100"
                style={{
                  top: (slotMinutes / 60) * HOUR,
                  height: (KEY_STEP / 60) * HOUR,
                  insetInlineStart: `${(slotIndex / 7) * 100}%`,
                  width: `${100 / 7}%`,
                }}
              />
              {/* Hour lines, and dotted half hours. */}
              <div aria-hidden="true" className="pointer-events-none absolute inset-0">
                {Array.from({ length: 24 }, (_, hour) => (
                  <div key={hour} className="absolute inset-x-0" style={{ top: hour * HOUR, height: HOUR }}>
                    {hour > 0 && <div className="border-t border-border/60" />}
                    <div className="absolute inset-x-0 border-t border-dotted border-border/60" style={{ top: HOUR / 2 }} />
                  </div>
                ))}
              </div>
              {days.map((day, index) => (
                <div key={day.getTime()} className="relative border-s">
                  {placeDay(timed, day).map((placed) => {
                    const dragging = drag !== null && drag.kind !== 'create' && occurrenceKey(drag.event) === occurrenceKey(placed.event)
                    return (
                      <EventBlock
                        key={occurrenceKey(placed.event)}
                        event={placed.event}
                        colour={colourOf(placed.event)}
                        top={placed.top}
                        length={placed.length}
                        lane={placed.lane}
                        lanes={placed.lanes}
                        faded={dragging && drag.moved}
                        time={formatTime(eventStart(placed.event), clock)}
                        resizable={writable(placed.event)}
                        onPointerDown={(pointer) => startMove(placed.event, pointer, index)}
                        onResize={(pointer) => startResize(placed.event, pointer, index)}
                        onOpen={() => openEditor({ kind: 'edit', event: placed.event })}
                        menu={menu.groupsFor(placed.event)}
                        onMenu={dropDrag}
                      />
                    )
                  })}
                  {index === todayIndex && (
                    <div aria-hidden="true" className="pointer-events-none absolute inset-x-0 z-10 h-0.5 bg-primary" style={{ top: nowTop }} />
                  )}
                  {drag !== null && drag.moved && drag.day === index && <DragGhost drag={drag} clock={clock} day={day} />}
                </div>
              ))}
            </div>
          </ActionMenu>
        </div>
      </div>
      {menu.dialogs}
    </div>
  )
}

function DragGhost({ drag, clock, day }: { drag: Drag; clock: ReturnType<typeof useClock>; day: Date }) {
  const start = drag.start
  const end = drag.kind === 'move' ? drag.start + drag.length : drag.end
  return (
    <div
      aria-hidden="true"
      className="pointer-events-none absolute inset-x-0.5 z-20 rounded-md border-2 border-dashed border-ring bg-muted/60 px-1.5 py-0.5 text-xs tabular-nums"
      style={{ top: (start / 60) * HOUR, height: Math.max(((Math.min(end, DAY_MINUTES) - start) / 60) * HOUR, 12) }}
    >
      {formatTime(atMinutes(day, start), clock)}–{formatTime(atMinutes(day, Math.min(end, DAY_MINUTES)), clock)}
    </div>
  )
}

function EventBlock({
  event,
  colour,
  top,
  length,
  lane,
  lanes,
  faded,
  time,
  resizable,
  onPointerDown,
  onResize,
  onOpen,
  menu,
  onMenu,
}: {
  event: SourceEvent
  colour: string
  top: number
  length: number
  lane: number
  lanes: number
  faded: boolean
  time: string
  resizable: boolean
  onPointerDown: (pointer: ReactPointerEvent) => void
  onResize: (pointer: ReactPointerEvent) => void
  onOpen: () => void
  menu: MenuAction[][]
  onMenu: () => void
}) {
  const t = useT()
  const height = (length / 60) * HOUR
  return (
    <div
      className={cn('absolute z-[1] px-px', faded && 'opacity-40')}
      style={{ top: (top / 60) * HOUR, height, insetInlineStart: `${(lane / lanes) * 100}%`, width: `${100 / lanes}%` }}
    >
      <ActionMenu groups={menu} onOpen={onMenu}>
        <button
          type="button"
          onPointerDown={onPointerDown}
          // A pointer press on a block that can move opens on release (it may become a drag); keys,
          // and blocks that can't move, open at once.
          onClick={(click) => {
            if (click.detail === 0 || !resizable) onOpen()
          }}
          className="flex h-full w-full min-w-0 gap-1.5 overflow-hidden rounded-md text-start outline-none focus-visible:ring-2 focus-visible:ring-ring"
          style={{ backgroundColor: tint(colour) }}
        >
          <span aria-hidden="true" className="w-[3px] shrink-0 self-stretch rounded-full" style={{ backgroundColor: colour }} />
          <span className="flex min-w-0 flex-col py-0.5 pe-1">
            <span dir="auto" className="truncate text-sm font-medium text-foreground bidi-start">
              {event.title || t('calendar.event.untitled')}
            </span>
            {height >= 40 && <span className="truncate text-xs text-muted-foreground tabular-nums">{time}</span>}
          </span>
        </button>
      </ActionMenu>
      {resizable && (
        <div
          aria-hidden="true"
          onPointerDown={onResize}
          className="absolute inset-x-1 bottom-0 h-1.5 cursor-ns-resize"
        />
      )}
    </div>
  )
}
