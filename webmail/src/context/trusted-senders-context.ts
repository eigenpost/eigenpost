/**
 * The signed-in user's trusted senders: mail from them renders with
 * remote content allowed. `TrustedSendersProvider` (trusted-senders-provider.tsx) holds
 * the list, fetched once per session when first used and again after each change.
 */
import { createContext, useContext, useEffect } from 'react'
import type { TrustedSender } from '@eigenpost/api/types'

export type TrustedSendersState =
  | { status: 'loading' }
  | { status: 'error' }
  | { status: 'ready'; senders: TrustedSender[] }

export interface TrustedSendersValue {
  state: TrustedSendersState
  /** Fetches the list the first time; later calls do nothing. */
  load: () => void
  /** Fetches the list again. */
  reload: () => void
  /** POSTs the (lower-cased) address or `@domain`; rejects with the request's error. */
  trust: (address: string) => Promise<void>
  /** DELETEs the address; rejects with the request's error. */
  untrust: (address: string) => Promise<void>
}

export const TrustedSendersContext = createContext<TrustedSendersValue | null>(null)

/** The list, loading it on first use. */
export function useTrustedSenders(): TrustedSendersValue {
  const value = useContext(TrustedSendersContext)
  if (value === null) {
    throw new Error('useTrustedSenders must be used within a TrustedSendersProvider')
  }
  const { load } = value
  useEffect(() => load(), [load])
  return value
}

/** Whether `address` (lower-cased) is in a loaded list: as itself, or, when the server verified the
 * sender, through an `@domain` entry for its domain or one above it. */
export function isTrusted(state: TrustedSendersState, address: string | null, verified: boolean): boolean {
  if (address === null || state.status !== 'ready') return false
  const domain = address.slice(address.lastIndexOf('@') + 1)
  return state.senders.some(({ address: entry }) => {
    if (entry === address) return true
    const trusted = entry.startsWith('@') ? entry.slice(1) : null
    return verified && trusted !== null && (domain === trusted || domain.endsWith(`.${trusted}`))
  })
}
