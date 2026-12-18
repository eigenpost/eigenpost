import type { Dispatch, RefObject } from 'react'
import { conversationListRow, conversationOfOne, liveConversationFlags, rowKey, type ListEvent, type ListRow } from './list-state'
import type { LiveListActions } from './types'

/**
 * Live updates for the open folder, applied to the list in place.
 * Conversations take any live change by reloading their first page: a
 * new, removed or changed message can join, leave or change any row. A new
 * message shows as a row of its own until that page lands.
 */
export function liveListActions({
  folder,
  grouped,
  listRows,
  listDispatch,
  listGeneration,
  requestFirstPage,
}: {
  folder: string | null
  grouped: boolean
  /** The folder list's rows as this render has them. */
  listRows: ListRow[]
  listDispatch: Dispatch<ListEvent>
  listGeneration: RefObject<number>
  requestFirstPage: () => void
}): LiveListActions {
  return {
    insert: (rows, rowsUidValidity) => {
      if (folder === null) return
      listDispatch({
        type: 'liveNew',
        rows: rows.map((message) =>
          grouped
            ? conversationListRow(folder, conversationOfOne(folder, message, rowsUidValidity), rowsUidValidity)
            : { folder, message, uidValidity: rowsUidValidity },
        ),
      })
      if (grouped) requestFirstPage()
    },
    previews: (previews, uids) => {
      if (folder === null) return
      listDispatch({ type: 'previewsLoaded', generation: listGeneration.current, folder, previews, uids })
    },
    remove: (uids) => {
      if (folder === null) return
      if (grouped) {
        requestFirstPage()
        return
      }
      listDispatch({ type: 'liveRemoved', keys: uids.map((uid) => rowKey(folder, uid)) })
    },
    flags: (changes) => {
      if (folder === null) return
      if (grouped) {
        // Opening unread mail marks it read, and the server echoes that back: a change
        // the rows already show is applied (or ignored) here, and only one they can't
        // settle reloads the page.
        const updates = liveConversationFlags(listRows, folder, changes)
        if (updates === null) requestFirstPage()
        else for (const update of updates) listDispatch({ type: 'conversationFlags', ...update })
        return
      }
      listDispatch({
        type: 'liveFlags',
        changes: changes.map((c) => ({ key: rowKey(folder, c.uid), flags: c.flags })),
      })
    },
    // The reloaded first page starts a fresh list when it lands (the data effect).
    reload: requestFirstPage,
  }
}
