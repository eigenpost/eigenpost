import { useEffect, type Dispatch, type RefObject, type SetStateAction } from 'react'
import { keyOf, rowKey, type ListRow } from '@/components/message-list/list-state'
import { rememberedUidValidity, rememberUidValidity } from '@/lib/opened-uidvalidity'
import { isReauthRequired, messageNotFound, openErrorText } from './helpers'
import { lookUpMessage } from './look-up-message'

/**
 * The message the URL names. One opened here (a row, Previous/Next) is already the
 * open one; any other (Back, Forward, a reload, a link) is looked up in the rows
 * shown, else fetched by UID. No such message, or one under another UIDVALIDITY than
 * this tab remembers for it (the folder was rebuilt), shows "Message not found" in the
 * pane, over the folder. A message this tab never opened is taken as it is.
 */
export function useAddressMessage({
  accountId,
  urlFolder,
  urlUid,
  selectedRef,
  orderRef,
  offlineRef,
  setSelectedMessage,
  setMissingMessage,
  setOpenMessageGone,
  setListRefused,
}: {
  accountId: string
  urlFolder: string
  urlUid: number | null
  selectedRef: RefObject<ListRow | null>
  orderRef: RefObject<ListRow[]>
  offlineRef: RefObject<boolean>
  setSelectedMessage: Dispatch<SetStateAction<ListRow | null>>
  setMissingMessage: Dispatch<SetStateAction<string | null>>
  setOpenMessageGone: Dispatch<SetStateAction<boolean>>
  setListRefused: Dispatch<SetStateAction<boolean>>
}) {
  useEffect(() => {
    setOpenMessageGone(false)
    setMissingMessage(null)
    if (urlUid === null) {
      setSelectedMessage(null)
      return
    }
    const key = rowKey(urlFolder, urlUid)
    const remembered = rememberedUidValidity(accountId, urlFolder, urlUid)
    const sameFolderState = (row: ListRow) => remembered === null || row.uidValidity === remembered
    const open = selectedRef.current
    if (open !== null && keyOf(open) === key && sameFolderState(open)) return
    setSelectedMessage(null)
    selectedRef.current = null
    const listed = orderRef.current.find((row) => keyOf(row) === key && sameFolderState(row))
    if (listed) {
      rememberUidValidity(accountId, urlFolder, urlUid, listed.uidValidity)
      setSelectedMessage(listed)
      selectedRef.current = listed
      return
    }
    return lookUpMessage(accountId, urlFolder, urlUid, {
      cached: (row) => {
        setMissingMessage(null)
        setSelectedMessage(row)
        selectedRef.current = row
      },
      found: (row) => {
        setSelectedMessage(row)
        selectedRef.current = row
      },
      notFound: () => {
        setSelectedMessage(null)
        selectedRef.current = null
        setMissingMessage(messageNotFound())
      },
      failed: (err, painted) => {
        if (isReauthRequired(err)) setListRefused(true)
        else if (!painted) setMissingMessage(openErrorText(err, offlineRef.current))
      },
    })
  }, [accountId, urlFolder, urlUid, selectedRef, orderRef, offlineRef, setSelectedMessage, setMissingMessage, setOpenMessageGone, setListRefused])
}
