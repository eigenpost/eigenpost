/**
 * The occurrences between two times across every source with calendars (mail accounts, linked
 * calendar accounts, subscriptions), merged and sorted, less those in calendars the person hid. Each
 * source is asked on its own and shows as it answers; one that fails is listed in `failed` while the
 * others still show. Loads again when the range or `version` changes. What a source answered is kept
 * in the calendar context by range, so a view opened again (another account's panel) shows it at once
 * and loads it again quietly.
 */
import { useCallback, useEffect, useMemo, useState } from 'react'
import { useHiddenCalendar } from '@/components/calendar/calendar-hooks'
import { ownerOf, useCalendar } from '@/context/calendar-context'
import { listEvents, listSubscriptionEvents } from '@/lib/api'
import { addDays, compareEvents, type SourceEvent, type SourceKind } from '@/lib/calendar-dates'

/** The server answers at most 62 days at a time. */
const MAX_DAYS = 62

/** Ranges kept across views; the oldest go first. */
const MAX_CACHED = 64

function remember(cache: Map<string, SourceEvent[]>, key: string, events: SourceEvent[]) {
  cache.delete(key)
  cache.set(key, events)
  if (cache.size > MAX_CACHED) cache.delete(cache.keys().next().value ?? key)
}

interface SourceResult {
  /** What the range was when these were asked for. */
  range: string
  events: SourceEvent[]
  failed: boolean
}

export interface CalendarEvents {
  events: SourceEvent[]
  /** No source has answered for this range yet. */
  loading: boolean
  /** Sources whose calendar server or link didn't answer, each by its address or name. */
  failed: { sourceId: string; name: string }[]
  retry: (sourceId: string) => void
}

/** One span of a source's occurrences, from the route its kind answers on. */
async function eventsOf(
  source: { kind: SourceKind; id: string },
  span: { from: Date; to: Date },
  signal: AbortSignal,
) {
  const range = { from: span.from.toISOString(), to: span.to.toISOString() }
  if (source.kind === 'subscription') return (await listSubscriptionEvents(source.id, range, { signal })).events
  return listEvents(ownerOf(source), range, { signal })
}

function kindOf(text: string): SourceKind {
  return text === 'link' || text === 'subscription' ? text : 'account'
}

/** `from`–`to` cut into spans the server accepts. */
function spans(from: Date, to: Date): { from: Date; to: Date }[] {
  const result: { from: Date; to: Date }[] = []
  let start = from
  while (start < to) {
    const limit = addDays(start, MAX_DAYS)
    const end = limit < to ? limit : to
    result.push({ from: start, to: end })
    start = end
  }
  return result
}

export function useCalendarEvents(from: Date, to: Date, enabled = true): CalendarEvents {
  const { sources, version, eventCache } = useCalendar()
  const hidden = useHiddenCalendar()
  const [results, setResults] = useState<Record<string, SourceResult>>({})
  const [retries, setRetries] = useState<Record<string, number>>({})
  const span = `${from.toISOString()}|${to.toISOString()}`
  const range = `${span}|${version}`
  const ready = sources.filter((source) => source.status === 'ready')
  // Kind and id, so the effect asks each by its own route and runs again only when the set changes.
  const readyKeys = ready.map((source) => `${source.kind}:${source.id}`).join(',')

  useEffect(() => {
    if (!enabled || readyKeys === '') return
    const controller = new AbortController()
    const [fromText, toText] = range.split('|')
    const start = new Date(fromText)
    const end = new Date(toText)
    for (const key of readyKeys.split(',')) {
      const source = { kind: kindOf(key.slice(0, key.indexOf(':'))), id: key.slice(key.indexOf(':') + 1) }
      const ask = async () => {
        try {
          const parts = await Promise.all(spans(start, end).map((span) => eventsOf(source, span, controller.signal)))
          // An occurrence across two spans comes back twice.
          const seen = new Set<string>()
          const events: SourceEvent[] = []
          for (const event of parts.flat()) {
            const seenKey = `${event.eventId}|${event.occurrence ?? ''}`
            if (seen.has(seenKey)) continue
            seen.add(seenKey)
            events.push({ ...event, sourceId: source.id, sourceKind: source.kind })
          }
          remember(eventCache, `${source.id}|${fromText}|${toText}`, events)
          setResults((prev) => ({ ...prev, [source.id]: { range, events, failed: false } }))
        } catch (err) {
          if (controller.signal.aborted) return
          console.warn('Loading the events failed', err)
          setResults((prev) => ({ ...prev, [source.id]: { range, events: [], failed: true } }))
        }
      }
      void ask()
    }
    return () => controller.abort()
    // `retries` asks again when a failed source is retried.
  }, [enabled, range, readyKeys, retries, eventCache])

  const retry = useCallback((sourceId: string) => {
    setResults((prev) => {
      const next = { ...prev }
      delete next[sourceId]
      return next
    })
    setRetries((prev) => ({ ...prev, [sourceId]: (prev[sourceId] ?? 0) + 1 }))
  }, [])

  // What this range answered last, here or in another view; else what this view showed before.
  const shownOf = useCallback(
    (sourceId: string) => eventCache.get(`${sourceId}|${span}`) ?? results[sourceId]?.events,
    [eventCache, span, results],
  )

  const events = useMemo(() => {
    const merged: SourceEvent[] = []
    for (const source of sources) {
      if (source.status !== 'ready') continue
      // An older range's events stay until the new ones arrive, so paging doesn't flash empty.
      const shown = shownOf(source.id)
      if (shown === undefined) continue
      // Left out here rather than asked for by id, so showing a calendar again needs no new request.
      merged.push(...shown.filter((event) => !hidden(event.sourceId, event.calendarId)))
    }
    return merged.sort(compareEvents)
  }, [shownOf, sources, hidden])

  const failed = ready
    .filter((source) => results[source.id]?.failed === true)
    .map((source) => ({ sourceId: source.id, name: source.name }))
  const loading = ready.length > 0 && ready.every((source) => shownOf(source.id) === undefined)

  return { events, loading, failed, retry }
}
