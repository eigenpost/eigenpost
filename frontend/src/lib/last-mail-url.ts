/**
 * The last mail URL shown in this tab: `/` (Back to Mail) returns to it,
 * open message and search included. Kept per signed-in user in
 * `sessionStorage["eigenpost-last-mail-url"]`, so it lasts for the tab only. Blocked or
 * malformed storage reads as nothing remembered.
 */
import { inSession, readStoredJson, writeStored } from '@/lib/stored'

const STORAGE_KEY = 'eigenpost-last-mail-url'

interface LastMailUrl {
  userId: string
  path: string
}

/** The mail URL `userId` last had open in this tab, or `null`. */
export function readLastMailUrl(userId: string): string | null {
  const parsed = readStoredJson(inSession, STORAGE_KEY)
  if (typeof parsed !== 'object' || parsed === null) return null
  const { userId: storedUser, path } = parsed as Partial<LastMailUrl>
  if (storedUser !== userId || typeof path !== 'string' || !path.startsWith('/mail/')) return null
  return path
}

/** Remembers `path` (pathname and search) as `userId`'s last mail URL in this tab. */
export function storeLastMailUrl(userId: string, path: string) {
  const value: LastMailUrl = { userId, path }
  writeStored(inSession, STORAGE_KEY, JSON.stringify(value))
}
