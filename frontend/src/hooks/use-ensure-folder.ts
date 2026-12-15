/**
 * Archive, Delete and Report spam on an account without that folder make it first, as
 * mail apps do, then act. `onCreated` refetches the folder list so the new folder shows.
 */
import { ensureSpecialFolder } from '@/lib/api'

export type EnsurableRole = 'archive' | 'trash' | 'junk'

/** Has the server make the folder for `role` and name it; `null` once `onError` showed why it couldn't. */
export function useEnsureFolder(accountId: string, onCreated: (() => void) | undefined, onError: (err: unknown, startedAt: number) => void) {
  return async (role: EnsurableRole): Promise<string | null> => {
    const startedAt = Date.now()
    try {
      const name = await ensureSpecialFolder(accountId, role)
      onCreated?.()
      return name
    } catch (err) {
      onError(err, startedAt)
      return null
    }
  }
}
