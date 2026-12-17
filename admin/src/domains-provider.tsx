/**
 * Loads the domain list once and shares it, so a domain added on one page shows everywhere at once.
 * While the server is checking a domain the list is asked for again every few seconds, so each row's
 * state fills in when its result arrives; once nothing is being checked it stops.
 */
import { useEffect, type ReactNode } from 'react'
import { listDomains } from '@eigenpost/api'
import { useAdminLoad } from '@/use-admin'
import { DomainsContext } from '@/domains-state'

/** How often the list is asked for again while a domain is being checked. */
const CHECKING_REFRESH_MS = 4000

export function DomainsProvider({ children }: { children: ReactNode }) {
  // Without a mail server here the server lists the domains added by hand, so every install has some.
  const domains = useAdminLoad(listDomains)
  const { data, loadedAt, reload } = domains
  const checking = (data ?? []).some((item) => item.checking === true)

  useEffect(() => {
    if (!checking) return
    const timer = window.setTimeout(reload, CHECKING_REFRESH_MS)
    return () => window.clearTimeout(timer)
  }, [checking, loadedAt, reload])

  return <DomainsContext.Provider value={domains}>{children}</DomainsContext.Provider>
}
