/**
 * One day's events from every account: all-day first, then by start. Each row opens the event in
 * the editor, and has a right-click menu; the empty space's makes a new event on the day. One under
 * way says so. A failing account says so in one line and the others still show.
 */
import type { ReactNode } from 'react'
import { PlusIcon } from 'lucide-react'
import { Button } from '@eigenpost/ui/components/button'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { Unavailable } from '@eigenpost/ui/components/unavailable'
import { cn } from '@eigenpost/ui/lib/utils'
import { ActionMenu, type MenuAction } from '@/components/action-menu'
import { useCalendar } from '@/context/calendar-context'
import { useClock } from '@/hooks/use-clock'
import { useT } from '@/i18n'
import { eventEnd, eventStart, occurrenceKey, occursOn, type SourceEvent } from '@/lib/calendar-dates'
import { formatDayHeading, formatTime } from '@/lib/calendar-format'
import { NEW_EVENT_MINUTES, newEventTimes, useEventColour } from './calendar-hooks'
import { useEventMenu, useSlotMenu } from './event-actions'
import type { CalendarEvents } from '@/hooks/use-calendar-events'

export function Agenda({
  day,
  now,
  data,
  canCreate,
  onNew,
}: {
  day: Date
  now: Date
  data: CalendarEvents
  /** Some calendar takes new events; otherwise New event shows disabled. */
  canCreate: string | undefined
  onNew: () => void
}) {
  const t = useT()
  const { openEditor } = useCalendar()
  const clock = useClock()
  const colourOf = useEventColour()
  const menu = useEventMenu()
  const slotGroups = useSlotMenu()
  const events = data.events.filter((event) => occursOn(event, day))

  return (
    <>
      {/* Down to the panel's foot, so its empty space has the day's menu too. */}
      <ActionMenu groups={slotGroups(day, newEventTimes(day, now, NEW_EVENT_MINUTES))}>
        <section aria-labelledby="agenda-day" className="flex min-h-full flex-col gap-1">
          <div className="flex items-center gap-1">
            <h3 id="agenda-day" className="min-w-0 flex-1 truncate ps-1 text-sm font-medium">
              {formatDayHeading(day, now)}
            </h3>
            {canCreate === undefined ? (
              <Button type="button" variant="ghost" size="icon-sm" aria-label={t('calendar.newEvent')} onClick={onNew}>
                <PlusIcon />
              </Button>
            ) : (
              <NewEventUnavailable reason={canCreate} />
            )}
          </div>
          {data.failed.map((failure) => (
            <p key={failure.sourceId} className="flex flex-wrap items-center gap-x-2 px-1 py-1 text-sm text-muted-foreground">
              <span className="min-w-0 wrap-break-word">{t('calendar.agenda.unavailableFor', { address: failure.name })}</span>
              <Button type="button" variant="link" size="sm" className="h-auto p-0" onClick={() => data.retry(failure.sourceId)}>
                {t('calendar.agenda.tryAgain')}
              </Button>
            </p>
          ))}
          {data.loading ? (
            <div className="flex flex-col gap-2 px-1 py-1" aria-busy="true">
              {[0, 1, 2].map((row) => (
                <Skeleton key={row} className="h-9 w-full" />
              ))}
            </div>
          ) : events.length === 0 ? (
            data.failed.length === 0 && <p className="px-1 py-2 text-sm text-muted-foreground">{t('calendar.agenda.none')}</p>
          ) : (
            <ul className="flex flex-col">
              {events.map((event) => (
                <AgendaRow
                  key={occurrenceKey(event)}
                  event={event}
                  now={now}
                  colour={colourOf(event)}
                  time={event.allDay ? null : formatTime(eventStart(event), clock)}
                  onOpen={() => openEditor({ kind: 'edit', event })}
                  menu={menu.groupsFor(event)}
                />
              ))}
            </ul>
          )}
        </section>
      </ActionMenu>
      {menu.dialogs}
    </>
  )
}

function NewEventUnavailable({ reason }: { reason: string }) {
  const t = useT()
  return (
    <UnavailableIcon reason={reason} label={t('calendar.newEvent')}>
      <PlusIcon />
    </UnavailableIcon>
  )
}

/** An icon button shown disabled with its reason. */
function UnavailableIcon({ reason, label, children }: { reason: string; label: string; children: ReactNode }) {
  return (
    <Unavailable reason={reason}>
      <Button type="button" variant="ghost" size="icon-sm" aria-label={label}>
        {children}
      </Button>
    </Unavailable>
  )
}

function AgendaRow({
  event,
  now,
  colour,
  time,
  onOpen,
  menu,
}: {
  event: SourceEvent
  now: Date
  colour: string
  time: string | null
  onOpen: () => void
  menu: MenuAction[][]
}) {
  const t = useT()
  const underway = !event.allDay && eventStart(event) <= now && eventEnd(event) > now
  const title = event.title || t('calendar.event.untitled')
  return (
    <li>
      <ActionMenu groups={menu}>
        <button
          type="button"
          onClick={onOpen}
          className="group flex w-full items-stretch gap-2 rounded-lg px-1 py-1.5 text-start outline-none transition-colors hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset"
        >
          {time !== null && (
            <span className="w-[4.5rem] shrink-0 pt-px text-sm whitespace-nowrap text-muted-foreground tabular-nums">{time}</span>
          )}
          <span
            aria-hidden="true"
            className={cn('w-[3px] shrink-0 rounded-full', underway ? 'self-stretch' : 'my-0.5 self-stretch')}
            style={{ backgroundColor: colour }}
          />
          <span className="flex min-w-0 flex-1 flex-col">
            <span className="flex items-baseline gap-2">
              <span dir="auto" className="min-w-0 flex-1 truncate text-sm font-medium bidi-start">
                {title}
              </span>
              {underway && <span className="shrink-0 text-xs font-medium text-brand-text">{t('calendar.agenda.now')}</span>}
            </span>
            {event.location !== '' && (
              <span dir="auto" className="truncate text-sm text-muted-foreground bidi-start">
                {event.location}
              </span>
            )}
          </span>
        </button>
      </ActionMenu>
    </li>
  )
}
