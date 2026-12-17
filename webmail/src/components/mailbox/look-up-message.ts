import { listMessagesByUid } from '@/lib/api'
import type { ListRow } from '@/components/message-list/list-state'
import { readCachedRow } from '@/lib/mail-cache/store'
import { rememberedUidValidity, rememberUidValidity } from '@/lib/opened-uidvalidity'

/**
 * Looks up one message by UID for the mailbox pane and the message window. The cached
 * row paints it at once, and is all there is offline; the server's reply still decides
 * whether it exists. No such message, or one under another UIDVALIDITY than this tab
 * remembers for it (the folder was renumbered), is `notFound`. `failed` gets whether the
 * cached row already painted. Returns the cancel.
 */
export function lookUpMessage(
  accountId: string,
  folder: string,
  uid: number,
  on: {
    cached: (row: ListRow) => void
    found: (row: ListRow) => void
    notFound: () => void
    failed: (err: unknown, painted: boolean) => void
  },
): () => void {
  let cancelled = false
  let answered = false
  let painted = false
  const remembered = rememberedUidValidity(accountId, folder, uid)
  const cachedRow = remembered === null ? Promise.resolve(null) : readCachedRow(accountId, folder, uid, remembered)
  void cachedRow.then((cached) => {
    if (cancelled || answered || cached === null) return
    painted = true
    on.cached(cached)
  })
  listMessagesByUid(accountId, folder, [uid])
    .then(({ messages, uidValidity }) => {
      if (cancelled) return
      answered = true
      const message = messages.find((m) => m.uid === uid)
      if (message === undefined || (remembered !== null && uidValidity !== remembered)) {
        on.notFound()
        return
      }
      rememberUidValidity(accountId, folder, uid, uidValidity)
      on.found({ folder, message, uidValidity })
    })
    .catch((err: unknown) => {
      if (cancelled) return
      console.warn('Looking up the message failed', err)
      // Not `answered`: offline the lookup fails before the cache is read, and the cached
      // row should still paint over the error.
      on.failed(err, painted)
    })
  return () => {
    cancelled = true
  }
}
