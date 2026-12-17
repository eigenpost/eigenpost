import { describe, expect, it } from 'vitest'
import { calendarLinkKind } from './calendar-link'

describe('calendarLinkKind', () => {
  it.each([
    ['https://zoom.us/meeting/attendee/x/ics?type=ics', '', 'add'],
    ['https://example.org/a.ICS', '', 'add'],
    ['https://example.org/calendar/google/add', '', null],
    ['webcal://example.org/h.ics', '', 'subscribe'],
    ['webcals://example.org/h', '', 'subscribe'],
    ['https://example.org/event?id=1', 'Add to calendar (.ics)', 'add'],
    ['https://example.org/event?id=1', 'iCal', 'add'],
    ['https://example.org/event?id=1', 'Add to calendar', null],
    ['ftp://example.org/a.ics', '', null],
    ['mailto:alice@example.com', 'a.ics', null],
    ['not a url', '', null],
  ] as const)('%s %s → %s', (href, text, kind) => {
    expect(calendarLinkKind(href, text)).toBe(kind)
  })
})
