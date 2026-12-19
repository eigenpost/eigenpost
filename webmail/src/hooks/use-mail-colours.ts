/**
 * Recolours a mail frame's document for the dark theme as soon as it is parsed, and says when it
 * may be shown: until then the frame would flash the mail's white page. The frame needs
 * `allow-same-origin` (never scripts) for the app to reach its document.
 */
import { useEffect, useState, type RefObject } from 'react'
import { adaptMailColours } from '@/lib/mail-colours'
import { onMailDocument } from '@/lib/mail-frame'
import type { MailRecolour } from '@/lib/sanitize-mail'

export function useMailColours(
  frameRef: RefObject<HTMLIFrameElement | null>,
  srcDoc: string,
  adapt: MailRecolour | null,
): boolean {
  // The document recoloured last; shown once it is the current one.
  const [doneFor, setDoneFor] = useState<string | null>(null)

  useEffect(() => {
    const frame = frameRef.current
    if (adapt === null || !frame) return
    return onMailDocument(frame, srcDoc, (doc) => {
      try {
        adaptMailColours(doc, adapt)
      } catch (error) {
        // The mail shows in its own colours rather than not at all.
        console.warn('Could not recolour the mail for the dark theme', error)
      }
      setDoneFor(srcDoc)
    })
  }, [frameRef, srcDoc, adapt])

  return adapt === null || doneFor === srcDoc
}
