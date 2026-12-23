/**
 * The Eigenpost version this server runs, and its upgrade: "Upgrade to …" asks who you are, then the service
 * on the server does it. The upgrade restarts everything, this app too, so the page asks again until the
 * server answers with how it ended, then loads itself anew for the new version. How the last one ended stays
 * on the page. Where the server can't be upgraded from here, the button stays, disabled, with the way.
 */
import { useCallback, useEffect, useState, type ReactNode } from 'react'
import { ExternalLinkIcon } from 'lucide-react'
import { ApiError, getUpgrade, startUpgrade } from '@eigenpost/api'
import type { UpgradeOperation } from '@eigenpost/api/types'
import { VerifyDialog, type VerifiedStep } from '@eigenpost/session/verify-dialog'
import { Button } from '@eigenpost/ui/components/button'
import { Notice } from '@eigenpost/ui/components/notice'
import { PhaseList } from '@eigenpost/ui/components/phase-list'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { Spinner } from '@eigenpost/ui/components/spinner'
import { UnavailableIf } from '@eigenpost/ui/components/unavailable'
import { AdminLoadError, Age } from '@/sections/admin-shared'
import { useOfflineReason } from '@/offline'
import { adminErrorText, useAdminLoad } from '@/use-admin'
import { useT, type TranslationKey } from '@/i18n'

const COMMAND = 'eigenpost upgrade'
const GUIDE = 'https://github.com/eigenpost/eigenpost/blob/main/docs/hosting/upgrading.md'
const ASK_EVERY = 3000

const PHASES = ['admin.upgrade.backup', 'admin.upgrade.download', 'admin.upgrade.restart'] as const satisfies readonly TranslationKey[]
/** The engine's steps before everything restarts; every other one belongs to the last phase. */
const PHASE_OF: Record<string, number> = { '': 0, Download: 0, Snapshot: 0, Settings: 1, Images: 1, Resolver: 1, Checks: 1, 'Mail server': 1, Eigenpost: 1 }
const UNDOING = 'Undoing the upgrade'

export function EigenpostVersion({ checks }: { checks: boolean }) {
  const t = useT()
  const offline = useOfflineReason()
  // With the daily check off, GitHub is asked only on "Check now".
  const [asked, setAsked] = useState(checks)
  const load = useCallback(() => getUpgrade(asked), [asked])
  const { data, error, loading, reload } = useAdminLoad(load)
  const [open, setOpen] = useState(false)

  if (data === null) {
    return error !== null ? (
      <AdminLoadError error={error} fallback="admin.upgrade.loadFailed" onRetry={reload} />
    ) : (
      <div role="status">
        <span className="sr-only">{t('admin.loading')}</span>
        <Skeleton className="h-16 w-full rounded-xl" />
      </div>
    )
  }

  const { newest, operation, service, checked } = data
  if (operation?.kind === 'upgrade' && operation.state === 'running') return <Upgrading started={operation} onFailed={reload} />

  const byHand = !service ? t('admin.upgrade.byHand', { command: COMMAND }) : newest?.automatic === false ? t('admin.upgrade.major', { command: COMMAND }) : undefined
  return (
    <section aria-labelledby="eigenpost-version" className="flex flex-col gap-4">
      <div className="flex flex-wrap items-start justify-between gap-x-4 gap-y-3">
        <div className="flex min-w-0 flex-col gap-1">
          <h2 id="eigenpost-version" className="text-base font-semibold tabular-nums">
            Eigenpost {data.version}
          </h2>
          <p role="status" className="flex flex-wrap items-center gap-x-3 gap-y-1 text-sm text-muted-foreground">
            {newest !== null ? (
              <>
                {t('admin.attention.newVersion', { version: newest.version })}
                <Elsewhere href={newest.notes}>{t('admin.attention.releaseNotes')}</Elsewhere>
              </>
            ) : checked ? (
              t('admin.upgrade.newest')
            ) : asked && service ? (
              t('admin.upgrade.unknown')
            ) : null}
          </p>
          {byHand !== undefined && (
            <p className="flex max-w-prose flex-wrap items-center gap-x-3 gap-y-1 text-sm text-muted-foreground">
              {byHand}
              <Elsewhere href={GUIDE}>{t('admin.attention.upgradeGuide')}</Elsewhere>
            </p>
          )}
        </div>
        {newest !== null ? (
          <UnavailableIf reason={byHand ?? offline}>
            <Button type="button" onClick={() => setOpen(true)}>
              {t('admin.upgrade.action', { version: newest.version })}
            </Button>
          </UnavailableIf>
        ) : (
          service && (
            <Button type="button" variant="outline" disabled={loading} onClick={() => (asked ? reload() : setAsked(true))}>
              {loading && <Spinner data-icon="inline-start" />}
              {t('admin.upgrade.check')}
            </Button>
          )
        )}
      </div>

      {operation?.kind === 'upgrade' && <Outcome operation={operation} />}

      {newest !== null && (
        <VerifyDialog open={open} onOpenChange={setOpen} action="upgrade" title={t('admin.upgrade.action', { version: newest.version })}>
          {(step) => <Confirm step={step} version={newest.version} onStarted={reload} />}
        </VerifyDialog>
      )}
    </section>
  )
}

/** A page elsewhere, in a new tab. */
function Elsewhere({ href, children }: { href: string; children: ReactNode }) {
  const t = useT()
  return (
    <a
      href={href}
      target="_blank"
      rel="noopener noreferrer"
      className="inline-flex min-h-6 items-center gap-1 rounded-sm underline underline-offset-4 outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
    >
      {children}
      <ExternalLinkIcon aria-hidden="true" className="size-3.5 rtl:-scale-x-100" /> <span className="sr-only">{t('admin.overview.opensNewTab')}</span>
    </a>
  )
}

function Outcome({ operation }: { operation: UpgradeOperation }) {
  const t = useT()
  const age = operation.ended !== null && (
    <>
      {' · '}
      <Age at={operation.ended} />
    </>
  )
  if (operation.state === 'failed') {
    return (
      <Notice tone="danger">
        <p>
          <span className="font-medium">{t('admin.upgrade.failed', { version: operation.to })}</span>
          {age}
        </p>
        {operation.error !== '' && <p className="first-letter:uppercase">{operation.error}</p>}
      </Notice>
    )
  }
  return (
    <p className="text-sm text-muted-foreground">
      {t('admin.upgrade.done', { from: operation.from, to: operation.to })}
      {age}
    </p>
  )
}

/** The dialog's last step, once verified: what it costs, and the button that starts it. */
function Confirm({ step, version, onStarted }: { step: VerifiedStep; version: string; onStarted: () => void }) {
  const t = useT()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)

  async function start() {
    setBusy(true)
    setError(null)
    try {
      await startUpgrade(step.grant)
      step.close()
      onStarted()
    } catch (err) {
      setBusy(false)
      const code = err instanceof ApiError ? err.code : undefined
      if (code === 'verification_required') step.reverify(t('admin.upgrade.verifyAgain'))
      else if (code === 'busy') setError(t('admin.upgrade.busy'))
      else if (code === 'newest_unknown') setError(t('admin.upgrade.unknown'))
      else setError(adminErrorText(err, 'admin.upgrade.startFailed'))
    }
  }

  return (
    <div className="flex flex-col gap-3">
      <p className="text-sm text-muted-foreground">{t('admin.upgrade.offline')}</p>
      {error !== null && <Notice tone="danger">{error}</Notice>}
      <Button type="button" autoFocus disabled={busy} className="w-full" onClick={() => void start()}>
        {busy && <Spinner data-icon="inline-start" />}
        {t('admin.upgrade.action', { version })}
      </Button>
    </div>
  )
}

/** The upgrade as it goes. The server answers nothing while it restarts: the last step stays, and it asks again. */
function Upgrading({ started, onFailed }: { started: UpgradeOperation; onFailed: () => void }) {
  const t = useT()
  const [operation, setOperation] = useState(started)
  const [away, setAway] = useState(false)

  useEffect(() => {
    let current = true
    let timer: ReturnType<typeof setTimeout>
    async function ask() {
      try {
        const { operation: now } = await getUpgrade(false)
        if (!current) return
        setAway(false)
        // The new version's own page, whose files are others.
        if (now?.state === 'done') return window.location.reload()
        if (now?.state !== 'running') return onFailed()
        setOperation(now)
      } catch (err) {
        if (!current) return
        console.info('No answer during the upgrade', err)
        setAway(true)
      }
      timer = setTimeout(() => void ask(), ASK_EVERY)
    }
    timer = setTimeout(() => void ask(), ASK_EVERY)
    return () => {
      current = false
      clearTimeout(timer)
    }
  }, [onFailed])

  const undoing = operation.step === UNDOING
  const phase = away ? 2 : (PHASE_OF[operation.step] ?? 2)
  return (
    <section aria-labelledby="eigenpost-version" className="flex flex-col gap-4">
      <div className="flex flex-col gap-1">
        <h2 id="eigenpost-version" className="text-base font-semibold tabular-nums">
          {t('admin.upgrade.running', { version: operation.to })}
        </h2>
        <p role="status" className="text-sm text-muted-foreground">
          {undoing ? t('admin.upgrade.undoing') : away ? t('admin.upgrade.away') : t('admin.upgrade.offline')}
        </p>
      </div>
      <PhaseList phases={PHASES.map((label) => t(label))} current={phase} stopped={undoing} spokenDone={(step) => t('admin.steps.done', { step })} />
    </section>
  )
}
