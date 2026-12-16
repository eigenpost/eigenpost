import { useCallback, useContext, useEffect, useMemo, useRef, useState, useSyncExternalStore, type ReactNode } from 'react'
import {
  AppConnectionContext,
  bannerText,
  MailConnectionContext,
  useAppConnection,
  type AppConnectionValue,
  type MailConnectionValue,
} from '@/context/connection-context'
import { SessionContext } from '@/context/session-context'
import { setEigenpostReporter } from '@/lib/api'
import { reconnectLiveNow } from '@/lib/event-stream'
import { setConnectionDown } from '@/lib/mail-cache/request-activity'

function subscribeOnline(onChange: () => void): () => void {
  window.addEventListener('online', onChange)
  window.addEventListener('offline', onChange)
  return () => {
    window.removeEventListener('online', onChange)
    window.removeEventListener('offline', onChange)
  }
}

function getOffline(): boolean {
  return !navigator.onLine
}

/** App-wide connection state. Mount once above the routes, with the banner. */
export function ConnectionProvider({ children }: { children: ReactNode }) {
  const browserOffline = useSyncExternalStore(subscribeOnline, getOffline)
  // Read without the hook, which throws: the provider is also mounted alone in tests.
  const session = useContext(SessionContext)?.session
  const offline = browserOffline || (session?.status === 'authenticated' && session.offline === true)
  const [eigenpostDown, setEigenpostDown] = useState(false)
  // The host stays while down: the stream's `server` event doesn't name it.
  const [mail, setMail] = useState<{ down: boolean; host?: string }>({ down: false })
  const setMailDown = useCallback(
    (down: boolean, host?: string) =>
      setMail((previous) => {
        const next = down ? (host ?? (previous.down ? previous.host : undefined)) : undefined
        return previous.down === down && previous.host === next ? previous : { down, host: next }
      }),
    [],
  )
  const { down: mailDown, host: mailHost } = mail

  // Requests and the live stream report whether Eigenpost answers.
  useEffect(() => {
    setEigenpostReporter(setEigenpostDown)
    return () => setEigenpostReporter(null)
  }, [])

  // Catch-up: when the banner goes away, the live stream reconnects without waiting
  // out its backoff, so replay or `reload` brings the folder up to date.
  const showing = bannerText({ offline, eigenpostDown, mailDown }) !== null
  const wasShowing = useRef(showing)
  useEffect(() => {
    if (wasShowing.current && !showing) reconnectLiveNow()
    wasShowing.current = showing
    setConnectionDown(showing)
  }, [showing])

  const value = useMemo<AppConnectionValue>(
    () => ({ offline, eigenpostDown, mailDown, mailHost, setEigenpostDown, setMailDown }),
    [offline, eigenpostDown, mailDown, mailHost, setMailDown],
  )
  return <AppConnectionContext value={value}>{children}</AppConnectionContext>
}

/**
 * The shown account's handle on `mailDown`. Mount inside the account-keyed mailbox:
 * unmounting clears `mailDown`, and its setter is ignored once unmounted.
 */
export function MailConnectionProvider({ children }: { children: ReactNode }) {
  const { mailDown, setMailDown: setAppMailDown } = useAppConnection()
  const mounted = useRef(false)

  useEffect(() => {
    mounted.current = true
    return () => {
      mounted.current = false
      setAppMailDown(false)
    }
  }, [setAppMailDown])

  const setMailDown = useCallback(
    (down: boolean, host?: string) => {
      if (mounted.current) setAppMailDown(down, host)
    },
    [setAppMailDown],
  )
  const value = useMemo<MailConnectionValue>(() => ({ mailDown, setMailDown }), [mailDown, setMailDown])
  return <MailConnectionContext value={value}>{children}</MailConnectionContext>
}
