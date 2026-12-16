/**
 * The last folder opened per account on this device (for the start folder
 * "last"): `localStorage["eigenpost-last-folder"]` maps account id → folder name. Blocked
 * or malformed storage reads as nothing remembered.
 */
import { inLocal, readStoredJson, writeStored } from '@/lib/stored'

const STORAGE_KEY = 'eigenpost-last-folder'

function readAll(): Record<string, string> {
  const parsed = readStoredJson(inLocal, STORAGE_KEY)
  if (typeof parsed !== 'object' || parsed === null || Array.isArray(parsed)) return {}
  const map: Record<string, string> = {}
  for (const [accountId, folder] of Object.entries(parsed)) {
    if (typeof folder === 'string' && folder !== '') map[accountId] = folder
  }
  return map
}

/** The folder last opened for `accountId` on this device, or `null`. */
export function readLastFolder(accountId: string): string | null {
  return readAll()[accountId] ?? null
}

/** Remembers `folder` as `accountId`'s last opened folder. */
export function storeLastFolder(accountId: string, folder: string) {
  const all = readAll()
  if (all[accountId] === folder) return
  all[accountId] = folder
  writeStored(inLocal, STORAGE_KEY, JSON.stringify(all))
}
