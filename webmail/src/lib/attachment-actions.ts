/**
 * Opening and saving one attachment, from the reading pane or a list row: only its part is
 * fetched. Safe types open in a tab, everything else downloads.
 */
import { t } from '@/i18n'
import { downloadAuthorizedFile, fetchMessagePart, messagePartUrl } from '@/lib/api'
import { attachmentName, viewableType } from '@/lib/message-parts'
import type { MessagePart } from '@eigenpost/api/types'
import type { NotifyInput } from '@eigenpost/ui/lib/notify'

/** The message a part belongs to. */
export interface PartSource {
  accountId: string
  folder: string
  uid: number
  uidValidity?: number
}

/** How long a `blob:` URL opened in a tab stays valid. */
const OPEN_URL_LIFETIME_MS = 60_000

/** A `text/plain` blob type with the part's charset, when it is a plain label. */
function viewBlobType(type: string, charset: string | undefined): string {
  if (type === 'text/plain' && charset && /^[a-z0-9._-]+$/i.test(charset)) return `text/plain;charset=${charset}`
  return type
}

/** Saves one attachment through `downloadAuthorizedFile` (a bare link can't carry the token). */
export async function saveAttachment(source: PartSource, part: MessagePart, report: (input: NotifyInput) => void) {
  const name = attachmentName(part)
  const startedAt = Date.now()
  try {
    await downloadAuthorizedFile(messagePartUrl(source.accountId, source.folder, source.uid, part.path, source.uidValidity), name)
  } catch (err) {
    console.warn(`download attachment ${part.path} failed`, err)
    report({ tone: 'danger', text: t('reading.messageContent.downloadFailedNamed', { name }), startedAt })
  }
}

/** Opens one attachment in a new tab when its type can't run as Eigenpost, else saves it. The
 * tab opens on the click (no pop-up block) and is pointed at a `blob:` carrying the safe type,
 * never the part's own. */
export async function openAttachment(source: PartSource, part: MessagePart, report: (input: NotifyInput) => void) {
  const type = viewableType(part.type)
  if (type === null) return saveAttachment(source, part, report)
  const tab = window.open('', '_blank')
  if (tab === null) return saveAttachment(source, part, report)
  tab.opener = null
  const name = attachmentName(part)
  const startedAt = Date.now()
  try {
    const { bytes } = await fetchMessagePart(source.accountId, source.folder, source.uid, part.path, source.uidValidity)
    const url = URL.createObjectURL(new Blob([bytes], { type: viewBlobType(type, part.charset) }))
    tab.location.href = url
    setTimeout(() => URL.revokeObjectURL(url), OPEN_URL_LIFETIME_MS)
  } catch (err) {
    tab.close()
    console.warn(`open attachment ${part.path} failed`, err)
    report({ tone: 'danger', text: t('reading.messageContent.openFailedNamed', { name }), startedAt })
  }
}

/** An attached message (`.eml`), which the reading pane opens in place. */
export function isAttachedMessage(part: MessagePart): boolean {
  return part.type === 'message/rfc822' || part.type === 'message/global'
}
