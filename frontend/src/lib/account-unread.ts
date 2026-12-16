/**
 * Each account's Inbox unread, by account id, from the new-mail stream: the notifier's holder tab
 * sets it from the stream's counts and the other tabs from what it shares (`hooks/use-notifier.ts`).
 * The account menu reads it for its bubbles.
 */
let unread: Readonly<Record<string, number>> = {}
const listeners = new Set<() => void>()

export function setAccountUnread(next: Readonly<Record<string, number>>): void {
  unread = next
  listeners.forEach((listener) => listener())
}

export function readAccountUnread(): Readonly<Record<string, number>> {
  return unread
}

export function subscribeAccountUnread(listener: () => void): () => void {
  listeners.add(listener)
  return () => listeners.delete(listener)
}
