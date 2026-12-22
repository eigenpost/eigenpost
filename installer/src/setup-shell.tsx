/**
 * Setup's frame, in the sign-in screen's look: the brand above one card holding its steps as a bar of
 * segments with "Step 2 of 3", the screen's title, then the screen. On a phone the card sits near the
 * top, where the keyboard leaves it in view.
 */
import { useContext, useEffect, useRef, type ReactNode } from 'react'
import { BrandLogo } from '@eigenpost/session/brand-logo'
import { brand, useBrand } from '@eigenpost/session/brand'
import { Card, CardContent } from '@eigenpost/ui/components/card'
import { cn } from '@eigenpost/ui/lib/utils'
import { BundledContext } from '@/bundled'
import { useT, type TranslationKey } from '@/i18n'

/** The screens before anything is installed, at the server's own address; then those at the admin app's. The
 * code is the way in, not a step, and Ready follows the last: neither shows the bar. A mail server
 * Eigenpost installed is taken without a screen. */
const BEFORE = ['run', 'names', 'addresses', 'install'] as const
const AFTER = ['server', 'administrator', 'purpose'] as const
type Step = (typeof BEFORE)[number] | (typeof AFTER)[number]
const STEP_LABEL: Record<Step, TranslationKey> = {
  run: 'setup.step.run',
  names: 'setup.step.names',
  addresses: 'setup.step.addresses',
  install: 'setup.step.install',
  server: 'setup.step.server',
  administrator: 'setup.step.administrator',
  purpose: 'setup.step.purpose',
}

export function SetupShell({ screen, title, children }: { screen: 'code' | Step | 'ready'; title: string; children: ReactNode }) {
  const bundled = useContext(BundledContext)
  const before = BEFORE.some((step) => step === screen)
  const steps: readonly Step[] = before ? BEFORE : bundled && screen !== 'server' ? AFTER.filter((step) => step !== 'server') : AFTER
  const t = useT()
  useBrand()
  const name = brand.name
  const heading = useRef<HTMLHeadingElement>(null)
  const current = steps.findIndex((step) => step === screen)
  useEffect(() => {
    document.title = `${t('setup.title')} · ${name}`
  }, [t, name])
  // The button that led here is gone: without a field that took focus, a screen reader starts at the title.
  useEffect(() => {
    if (document.activeElement === document.body) heading.current?.focus()
  }, [])

  return (
    <main className="relative flex min-h-app flex-col items-center justify-start gap-6 bg-background p-4 pt-8 text-foreground sm:justify-center sm:p-6">
      <BrandLogo className="text-sm" />
      <Card className="w-full max-w-md">
        <CardContent className="flex flex-col gap-4">
          {current >= 0 && (
            <div className="flex flex-col gap-2">
              <ol aria-label={t('setup.steps')} className="flex gap-1">
                {steps.map((step, index) => (
                  <li key={step} aria-current={index === current ? 'step' : undefined} className="flex flex-1 items-center">
                    <span
                      aria-hidden="true"
                      className={cn('block w-full rounded-full', index === current ? 'h-1.5 bg-primary' : index < current ? 'h-1 bg-primary/60' : 'h-1 bg-foreground/12')}
                    />
                    <span className="sr-only">{index < current ? t('setup.stepDone', { step: t(STEP_LABEL[step]) }) : t(STEP_LABEL[step])}</span>
                  </li>
                ))}
              </ol>
              <p className="text-xs text-muted-foreground tabular-nums">{t('setup.stepOf', { step: current + 1, count: steps.length })}</p>
            </div>
          )}
          <h1 ref={heading} tabIndex={-1} className="text-lg font-semibold tracking-tight text-balance outline-none">
            {title}
          </h1>
          {children}
        </CardContent>
      </Card>
    </main>
  )
}

/** The row of buttons under a screen: Back at the start, the way on at the end. */
export function SetupActions({ back, children }: { back?: ReactNode; children: ReactNode }) {
  return (
    <div className="mt-2 flex flex-wrap-reverse items-center justify-between gap-2">
      {back}
      <div className="ms-auto">{children}</div>
    </div>
  )
}
