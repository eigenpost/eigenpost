/**
 * New mail as the notification stream names it, for the folder list open in this tab: the
 * notification often comes before the folder's own stream reports the message.
 */
import type { ArrivedMessage } from '@/lib/notification-stream'

type ArrivalListener = (messages: ArrivedMessage[]) => void

const listeners = new Set<ArrivalListener>()

/** Returns the function that removes `listener`. */
export function onMailArrived(listener: ArrivalListener): () => void {
  listeners.add(listener)
  return () => {
    listeners.delete(listener)
  }
}

export function mailArrived(messages: ArrivedMessage[]): void {
  for (const listener of listeners) listener(messages)
}
