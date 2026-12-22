/**
 * The install as it goes. This page's own server ends when the new services take its ports, so from then on
 * it waits for the admin app's address to answer, where setup goes on.
 */
import { useEffect, useState } from 'react'
import { CircleCheckIcon, CircleIcon } from 'lucide-react'
import { getInstall, startInstall } from '@eigenpost/api'
import type { InstallProgress } from '@eigenpost/api/types'
import { Button } from '@eigenpost/ui/components/button'
import { Notice } from '@eigenpost/ui/components/notice'
import { Spinner } from '@eigenpost/ui/components/spinner'
import { cn } from '@eigenpost/ui/lib/utils'
import { SetupActions, SetupShell } from '@/setup-shell'
import { needsCode, setupErrorText } from '@/setup-errors'
import { useLatest } from '@/use-latest'
import { useT, type TranslationKey } from '@/i18n'

const ASK_EVERY = 2000
/** A new server has its certificate within a minute or so; after this something is wrong. */
const LATE_AFTER = 180_000

const PHASES = ['setup.install.download', 'setup.install.configure', 'setup.install.start'] as const satisfies readonly TranslationKey[]
/** The engine's steps before its services start; every other one belongs to the last phase. */
const PHASE_OF: Record<string, number> = { '': 0, Settings: 0, Images: 0, Resolver: 1, Checks: 1, 'Mail server': 1, Eigenpost: 1 }

/** Whether the page at `url` answers with a certificate the browser takes: it loads that page's icon, which
 * the page policy allows from anywhere. */
function answers(url: string): Promise<boolean> {
  return new Promise((resolve) => {
    const icon = new Image()
    const timer = setTimeout(() => resolve(false), 10_000)
    const end = (loaded: boolean) => {
      clearTimeout(timer)
      resolve(loaded)
    }
    icon.addEventListener('load', () => end(true))
    icon.addEventListener('error', () => end(false))
    icon.src = new URL(`/favicon.svg?${Date.now()}`, url).href
  })
}

export function InstallStep({ interrupted }: { interrupted: (err: unknown) => boolean }) {
  const t = useT()
  const [progress, setProgress] = useState<InstallProgress | null>(null)
  /** This page's server is gone, or done: setup goes on at the admin app's address. */
  const [moving, setMoving] = useState(false)
  const [late, setLate] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const next = progress?.next ?? null
  const known = next !== null
  const failed = progress?.operation?.state === 'failed'
  const leave = useLatest(interrupted)

  useEffect(() => {
    if (moving || failed) return
    let current = true
    let timer: ReturnType<typeof setTimeout>
    async function ask() {
      try {
        const now = await getInstall()
        if (!current) return
        setProgress(now)
        if (now.operation?.state === 'done') setMoving(true)
      } catch (err) {
        if (!current) return
        if (needsCode(err)) leave.current(err)
        // Before the first answer there is nowhere to go on to: ask again.
        else if (known) setMoving(true)
      }
      timer = setTimeout(() => void ask(), ASK_EVERY)
    }
    void ask()
    return () => {
      current = false
      clearTimeout(timer)
    }
  }, [moving, failed, known, leave])

  useEffect(() => {
    if (!moving || next === null) return
    let current = true
    let timer: ReturnType<typeof setTimeout>
    const started = Date.now()
    async function look(url: string) {
      if (await answers(url)) {
        if (current) window.location.assign(url)
        return
      }
      if (!current) return
      if (Date.now() - started > LATE_AFTER) setLate(true)
      timer = setTimeout(() => void look(url), ASK_EVERY)
    }
    void look(next)
    return () => {
      current = false
      clearTimeout(timer)
    }
  }, [moving, next])

  async function again() {
    setError(null)
    try {
      setProgress(await startInstall())
    } catch (err) {
      if (!interrupted(err)) setError(setupErrorText(err, 'setup.install.failed'))
    }
  }

  const phase = moving ? 2 : (PHASE_OF[progress?.operation?.step ?? ''] ?? 2)
  const host = next === null ? '' : new URL(next).host
  return (
    <SetupShell screen="install" title={t('setup.step.install')}>
      <ol className="flex flex-col gap-3">
        {PHASES.map((label, index) => (
          <li key={label} aria-current={index === phase ? 'step' : undefined} className={cn('flex items-center gap-3 text-sm', index > phase && 'text-muted-foreground')}>
            {index < phase ? (
              <CircleCheckIcon aria-hidden="true" className="size-4 shrink-0 text-success" />
            ) : index === phase && !failed ? (
              <Spinner />
            ) : (
              <CircleIcon aria-hidden="true" className="size-4 shrink-0 text-foreground/25" />
            )}
            {index < phase ? (
              <>
                <span aria-hidden="true">{t(label)}</span>
                <span className="sr-only">{t('setup.stepDone', { step: t(label) })}</span>
              </>
            ) : (
              t(label)
            )}
          </li>
        ))}
      </ol>
      {failed && <Notice tone="danger">{progress?.operation?.error || t('setup.install.failed')}</Notice>}
      {error !== null && <Notice tone="danger">{error}</Notice>}
      {progress !== null && progress.forwards.length > 0 && (
        <div className="flex flex-col gap-1.5">
          <h2 className="text-sm font-medium">{t('setup.install.forwards')}</h2>
          <dl className="flex flex-col divide-y overflow-hidden rounded-xl border font-mono text-xs" dir="ltr">
            {progress.forwards.map((forward) => (
              <div key={forward.host} className="flex flex-col gap-0.5 px-3 py-2">
                <dt className="break-all">https://{forward.host}</dt>
                <dd className="break-all text-muted-foreground">{forward.to}</dd>
              </div>
            ))}
          </dl>
        </div>
      )}
      {next !== null && !failed && !late && (
        <p role="status" className="text-sm text-muted-foreground">
          {t('setup.install.moving', { host })}
        </p>
      )}
      {late && <Notice tone="warning">{t('setup.install.late', { host, command: 'eigenpost status' })}</Notice>}
      {failed && (
        <SetupActions>
          <Button type="button" onClick={() => void again()}>
            {t('auth.session.retry')}
          </Button>
        </SetupActions>
      )}
    </SetupShell>
  )
}
