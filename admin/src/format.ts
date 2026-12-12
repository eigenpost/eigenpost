import { formatLocale, timeOptions } from '@eigenpost/i18n/format-date'

/** A day with its year, in the language showing: "7 Nov 2026". */
export function formatDay(iso: string): string {
  const parsed = new Date(iso)
  if (Number.isNaN(parsed.getTime())) return iso
  return new Intl.DateTimeFormat(formatLocale(), { day: 'numeric', month: 'short', year: 'numeric' }).format(parsed)
}

/** Two moments as one short range of days, in the language showing: "3–4 Dec 2026". */
export function formatPeriod(start: string, end: string): string {
  const from = new Date(start)
  const to = new Date(end)
  if (Number.isNaN(from.getTime()) || Number.isNaN(to.getTime())) return `${start} – ${end}`
  // A range must run forwards; a report with its ends swapped still reads.
  if (from > to) return formatPeriod(end, start)
  return new Intl.DateTimeFormat(formatLocale(), { day: 'numeric', month: 'short', year: 'numeric' }).formatRange(from, to)
}

/** A clock time, "14:05" or "2:05 PM" as the language has it: when a list was last loaded. */
export function formatClock(at: Date): string {
  const locale = formatLocale()
  return new Intl.DateTimeFormat(locale, timeOptions(locale)).format(at)
}

const AGE_UNITS: ReadonlyArray<[Intl.RelativeTimeFormatUnit, number]> = [
  ['day', 86_400_000],
  ['hour', 3_600_000],
  ['minute', 60_000],
]

/** How long ago `at` was, in words ("5 min. ago"), in the language showing. */
export function formatAge(at: string, now: number = Date.now()): string {
  const elapsed = Date.parse(at) - now
  const format = new Intl.RelativeTimeFormat(formatLocale(), { numeric: 'auto', style: 'short' })
  for (const [unit, size] of AGE_UNITS) {
    if (Math.abs(elapsed) >= size) return format.format(Math.round(elapsed / size), unit)
  }
  return format.format(0, 'minute')
}
