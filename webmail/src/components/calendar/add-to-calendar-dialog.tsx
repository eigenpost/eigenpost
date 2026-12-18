/**
 * Add to calendar: a calendar file from a link in a message, or an `.ics` attachment,
 * read by the server, its events listed, and added to a calendar the person picks through the
 * calendar import. A link that isn't a calendar can still be opened as a link.
 */
import { useEffect, useId, useState } from 'react'
import { useNavigate } from 'react-router'
import type { CalendarFileRead } from '@eigenpost/api/types'
import { Button } from '@eigenpost/ui/components/button'
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@eigenpost/ui/components/dialog'
import { Label } from '@eigenpost/ui/components/label'
import { Notice } from '@eigenpost/ui/components/notice'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@eigenpost/ui/components/select'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { Spinner } from '@eigenpost/ui/components/spinner'
import { UnavailableIf } from '@eigenpost/ui/components/unavailable'
import { useNotify } from '@eigenpost/ui/lib/notify'
import { ownerOf, useCalendar } from '@/context/calendar-context'
import { useOfflineReason } from '@/context/connection-context'
import { useClock } from '@/hooks/use-clock'
import { useT } from '@/i18n'
import { ApiError, importCalendar, readCalendarFile } from '@/lib/api'
import { calendarKey, dayKey, eventEnd, eventStart } from '@/lib/calendar-dates'
import { calendarErrorMessage } from '@/lib/calendar-errors'
import { formatEventWhen } from '@/lib/calendar-format'
import { inLocal, writeStored } from '@/lib/stored'
import { LAST_CALENDAR_KEY, lastTarget, useNewEventTargets } from './calendar-hooks'
import { CALENDAR_PATH } from './calendar-panel'

/** A link the server fetches, or a file (an attachment) fetched when the dialog opens. */
export type CalendarFileSource = { url: string } | { file: () => Promise<Blob> }

type ReadState = { status: 'loading' } | { status: 'ready'; data: CalendarFileRead } | { status: 'failed'; err: unknown }

export function AddToCalendarDialog({ source, onClose }: { source: CalendarFileSource; onClose: () => void }) {
  const t = useT()
  const clock = useClock()
  const notify = useNotify()
  const navigate = useNavigate()
  const offlineReason = useOfflineReason()
  const { sources, eventsChanged } = useCalendar()
  const targets = useNewEventTargets()
  const [read, setRead] = useState<ReadState>({ status: 'loading' })
  const [chosen, setChosen] = useState<string | null>(null)
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const labelId = useId()

  useEffect(() => {
    let current = true
    const run = async () => {
      try {
        const data = await readCalendarFile('url' in source ? { url: source.url } : { file: await source.file() })
        if (current) setRead({ status: 'ready', data })
      } catch (err) {
        if (current) setRead({ status: 'failed', err })
      }
    }
    void run()
    return () => {
      current = false
    }
  }, [source])

  // Every writable calendar of the accounts and linked accounts; never a subscription.
  const writable = sources.filter((entry) => entry.kind !== 'subscription' && entry.status === 'ready')
  const several = writable.filter((entry) => entry.calendars.some((calendar) => !calendar.readOnly)).length > 1
  const choices = writable.flatMap((entry) =>
    entry.calendars
      .filter((calendar) => !calendar.readOnly)
      .map((calendar) => ({
        value: calendarKey(entry.id, calendar.id),
        label: several ? `${calendar.name} · ${entry.name}` : calendar.name,
        owner: ownerOf(entry),
        calendarId: calendar.id,
      })),
  )
  const value = chosen ?? lastTarget(targets)?.key ?? choices[0]?.value ?? null
  const choice = choices.find((entry) => entry.value === value)
  const addReason = offlineReason ?? (choices.length === 0 ? t('calendar.sheet.unavailable') : undefined)

  const failure =
    read.status !== 'failed'
      ? null
      : read.err instanceof ApiError && read.err.code === 'not_a_calendar'
        ? t('calendar.add.notCalendar')
        : read.err instanceof ApiError && read.err.code === 'calendar_link_unreachable'
          ? t('calendar.add.unreachable')
          : calendarErrorMessage(read.err)

  async function add() {
    if (read.status !== 'ready' || choice === undefined || pending) return
    setPending(true)
    setError(null)
    try {
      const result = await importCalendar(choice.owner, choice.calendarId, new Blob([read.data.ics], { type: 'text/calendar' }))
      const done = result.added + result.updated
      if (done === 0) {
        setError(t('calendar.add.none'))
        return
      }
      // Refused storage: the next one starts in the first calendar instead.
      writeStored(inLocal, LAST_CALENDAR_KEY, choice.value)
      eventsChanged()
      const first = read.data.events[0]
      notify({
        tone: 'success',
        text:
          result.failed.length === 0
            ? t('calendar.add.added')
            : t('settings.calendar.importedSome', { done, total: done + result.failed.length }),
        ...(first !== undefined
          ? {
              action: {
                label: t('calendar.menu.open'),
                onAction: () => void navigate(`${CALENDAR_PATH}?day=${dayKey(eventStart(first))}`),
              },
            }
          : {}),
      })
      onClose()
    } catch (err) {
      setError(calendarErrorMessage(err))
    } finally {
      setPending(false)
    }
  }

  function openLink() {
    if ('url' in source) window.open(source.url, '_blank', 'noopener,noreferrer')
    onClose()
  }

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !pending) onClose()
      }}
    >
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t('calendar.add.title')}</DialogTitle>
        </DialogHeader>

        {read.status === 'loading' && (
          <div role="status" className="flex flex-col gap-2">
            <span className="sr-only">{t('calendar.add.loading')}</span>
            <Skeleton className="h-4 w-2/3" />
            <Skeleton className="h-3 w-1/2" />
          </div>
        )}

        {failure !== null && <Notice tone="danger">{failure}</Notice>}

        {read.status === 'ready' && (
          <>
            <ul className="-mx-4 flex max-h-72 flex-col gap-3 overflow-y-auto px-4">
              {read.data.events.map((event, index) => (
                <li key={index} className="flex min-w-0 flex-col gap-0.5">
                  <span dir="auto" className="font-medium wrap-break-word">
                    {event.title.trim() === '' ? t('calendar.event.untitled') : event.title}
                  </span>
                  <span className="text-muted-foreground tabular-nums">
                    {formatEventWhen(eventStart(event), eventEnd(event), event.allDay, clock)}
                  </span>
                  {event.location.trim() !== '' && (
                    <span dir="auto" className="text-muted-foreground wrap-break-word">
                      {event.location}
                    </span>
                  )}
                  {event.repeats === true && <span className="text-muted-foreground">{t('calendar.add.repeats')}</span>}
                </li>
              ))}
              {read.data.more !== undefined && read.data.more > 0 && (
                <li className="text-muted-foreground">{t('calendar.page.more', { count: read.data.more })}</li>
              )}
            </ul>
            {choices.length > 0 && (
              <div className="flex flex-col gap-1.5">
                <Label id={labelId}>{t('calendar.editor.calendar')}</Label>
                <Select
                  value={value}
                  disabled={pending}
                  items={choices.map((entry) => ({ value: entry.value, label: entry.label }))}
                  onValueChange={(next: string | null) => {
                    if (next !== null) setChosen(next)
                  }}
                >
                  <SelectTrigger aria-labelledby={labelId} className="w-full">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {choices.map((entry) => (
                      <SelectItem key={entry.value} value={entry.value}>
                        {entry.label}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
            )}
            {error !== null && <Notice tone="danger">{error}</Notice>}
          </>
        )}

        <DialogFooter>
          <Button type="button" variant="outline" disabled={pending} onClick={onClose}>
            {t('common.cancel')}
          </Button>
          {read.status === 'failed' ? (
            'url' in source && (
              <Button type="button" onClick={openLink}>
                {t('calendar.add.openLink')}
              </Button>
            )
          ) : (
            <UnavailableIf reason={addReason}>
              <Button
                type="button"
                disabled={read.status !== 'ready' || pending}
                aria-busy={pending || undefined}
                onClick={() => void add()}
              >
                {pending && <Spinner data-icon="inline-start" />}
                {t('calendar.add.add')}
              </Button>
            </UnavailableIf>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
