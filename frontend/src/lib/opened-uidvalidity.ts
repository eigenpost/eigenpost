/**
 * The address names a message by folder and UID only. A server that rebuilds a folder reuses UIDs, so the
 * tab remembers the UIDVALIDITY of each message it opened: a reload then still tells the message it showed
 * from a different one that took its UID. Kept per tab (a window opened from the tab gets a copy) and
 * capped, oldest dropped first.
 */
import { inSession, readStoredJson, writeStored } from '@/lib/stored'

export const OPENED_KEY = 'eigenpost-opened-uidvalidity'
const OPENED_MAX = 100

function openedKey(accountId: string, folder: string, uid: number): string {
  return JSON.stringify([accountId, folder, uid])
}

function readOpened(): Record<string, number> {
  const parsed = readStoredJson(inSession, OPENED_KEY)
  return parsed !== null && typeof parsed === 'object' ? (parsed as Record<string, number>) : {}
}

/** The UIDVALIDITY this tab saw `uid` in `folder` with, or `null` when it never opened it. */
export function rememberedUidValidity(accountId: string, folder: string, uid: number): number | null {
  const value = readOpened()[openedKey(accountId, folder, uid)]
  return typeof value === 'number' ? value : null
}

export function rememberUidValidity(accountId: string, folder: string, uid: number, uidValidity: number | undefined) {
  if (uidValidity === undefined) return
  const key = openedKey(accountId, folder, uid)
  const opened = readOpened()
  delete opened[key]
  opened[key] = uidValidity
  const keys = Object.keys(opened)
  for (const old of keys.slice(0, Math.max(0, keys.length - OPENED_MAX))) delete opened[old]
  writeStored(inSession, OPENED_KEY, JSON.stringify(opened))
}
