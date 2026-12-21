/**
 * Setup is done: where the admin app and the webmail are. This page's own server stops now and the admin
 * app takes its address over, so the way there opens once that answers.
 */
import { useEffect, useState } from 'react'
import { ApiError, getSetup } from '@eigenpost/api'
import type { SetupResult } from '@eigenpost/api/types'
import { Button } from '@eigenpost/ui/components/button'
import { Spinner } from '@eigenpost/ui/components/spinner'
import { SetupActions, SetupShell } from '@/setup-shell'
import { useT } from '@/i18n'

const ASK_EVERY = 1000
/** After this the button works whatever answers: a proxy may answer in the admin app's place. */
const GIVE_UP_AFTER = 60_000

/** Whether the admin app answers here, which has no setup to show. */
function useAdminUp(): boolean {
  const [up, setUp] = useState(false)
  useEffect(() => {
    if (up) return
    let current = true
    let timer: ReturnType<typeof setTimeout>
    const started = Date.now()
    async function ask() {
      let answered = false
      try {
        await getSetup()
      } catch (err) {
        // Anything else is the wait itself: nothing listens yet, or the web server says so.
        answered = err instanceof ApiError && err.status === 404
      }
      if (!current) return
      if (answered || Date.now() - started > GIVE_UP_AFTER) setUp(true)
      else timer = setTimeout(() => void ask(), ASK_EVERY)
    }
    void ask()
    return () => {
      current = false
      clearTimeout(timer)
    }
  }, [up])
  return up
}

export function ReadyStep({ result }: { result: SetupResult }) {
  const t = useT()
  const up = useAdminUp()
  const rows = [
    { label: t('setup.ready.admin'), url: result.admin },
    { label: t('setup.ready.webmail'), url: result.webmail },
  ]
  return (
    <SetupShell screen="ready" title={t('setup.ready.title')}>
      <dl className="flex flex-col divide-y overflow-hidden rounded-xl border">
        {rows.map(
          ({ label, url }) =>
            url !== null && (
              <div key={label} className="flex flex-col gap-1 px-3 py-2.5 sm:flex-row sm:items-baseline sm:gap-3">
                <dt className="shrink-0 text-xs text-muted-foreground sm:w-32">{label}</dt>
                <dd dir="ltr" className="min-w-0 flex-1 font-mono text-xs break-all">
                  {url}
                </dd>
              </div>
            ),
        )}
      </dl>
      <SetupActions>
        <Button type="button" disabled={!up} onClick={() => window.location.assign(result.admin)}>
          {!up && <Spinner data-icon="inline-start" />}
          {up ? t('setup.ready.open') : t('auth.setup.starting')}
        </Button>
      </SetupActions>
    </SetupShell>
  )
}
