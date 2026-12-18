/**
 * When each account was last opened on this device, so the account menu can keep the ones in use
 * in reach. Kept per device: on another device other accounts may be the ones in use.
 */
import { inLocal, readStoredJson, writeStored } from '@/lib/stored'

const KEY = 'eigenpost.recentAccounts'

function readUsed(): Record<string, number> {
  const stored = readStoredJson(inLocal, KEY)
  return stored !== null && typeof stored === 'object' && !Array.isArray(stored) ? (stored as Record<string, number>) : {}
}

/** Notes that `id` is the account open now. */
export function markAccountUsed(id: string): void {
  writeStored(inLocal, KEY, JSON.stringify({ ...readUsed(), [id]: Date.now() }))
}

/** `accounts`, the most recently opened first; never-opened ones keep their order, last. */
export function byRecentUse<T extends { id: string }>(accounts: readonly T[]): T[] {
  const used = readUsed()
  const at = (account: T) => (typeof used[account.id] === 'number' ? used[account.id] : 0)
  return [...accounts].sort((a, b) => at(b) - at(a))
}
