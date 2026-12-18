/** Which links in a message are calendar links: a `webcal:` feed to subscribe to, or an
 * `http(s)` link to an `.ics` file to add. Anything else opens as a link. */

export type CalendarLinkKind = 'add' | 'subscribe'

/** `subscribe` for `webcal:`/`webcals:`; `add` for an `http(s)` link whose path ends in `.ics` or
 * `/ics` (any case) or whose text names `.ics` or iCal; else `null`. */
export function calendarLinkKind(href: string, text = ''): CalendarLinkKind | null {
  const url = URL.parse(href.trim())
  if (url === null) return null
  if (url.protocol === 'webcal:' || url.protocol === 'webcals:') return 'subscribe'
  if (url.protocol !== 'http:' && url.protocol !== 'https:') return null
  const path = url.pathname.toLowerCase()
  if (path.endsWith('.ics') || path.endsWith('/ics')) return 'add'
  return /\.ics\b|\bical\b/i.test(text) ? 'add' : null
}
