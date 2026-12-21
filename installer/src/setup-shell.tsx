/**
 * Setup's frame, in the sign-in screen's look: the brand above one card holding its steps as a bar of
 * segments with "Step 2 of 3", the screen's title, then the screen. On a phone the card sits near the
 * top, where the keyboard leaves it in view.
 */
import { useEffect, useRef, type ReactNode } from 'react'
import { BrandLogo } from '@eigenpost/session/brand-logo'
import { brand, useBrand } from '@eigenpost/session/brand'
import { Card, CardContent } from '@eigenpost/ui/components/card'
import { cn } from '@eigenpost/ui/lib/utils'
import { useT, type TranslationKey } from '@/i18n'

/** The screens after the code, in order; the code is the way in, not a step, and Ready follows the last. */
const STEPS = ['server', 'administrator', 'purpose'] as const
const STEP_LABEL: Record<(typeof STEPS)[number], TranslationKey> = {
  server: 'setup.step.server',
  administrator: 'setup.step.administrator',
  purpose: 'setup.step.purpose',
}

export function SetupShell({ screen, title, children }: { screen: 'code' | (typeof STEPS)[number] | 'ready'; title: string; children: ReactNode }) {
  const t = useT()
  useBrand()
  const name = brand.name
  const heading = useRef<HTMLHeadingElement>(null)
  const current = screen === 'code' ? -1 : screen === 'ready' ? STEPS.length : STEPS.indexOf(screen)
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
          <div className="flex flex-col gap-2">
            <ol aria-label={t('setup.steps')} className="flex gap-1">
              {STEPS.map((step, index) => (
                <li key={step} aria-current={index === current ? 'step' : undefined} className="flex flex-1 items-center">
                  <span
                    aria-hidden="true"
                    className={cn('block w-full rounded-full', index === current ? 'h-1.5 bg-primary' : index < current ? 'h-1 bg-primary/60' : 'h-1 bg-foreground/12')}
                  />
                  <span className="sr-only">{index < current ? t('setup.stepDone', { step: t(STEP_LABEL[step]) }) : t(STEP_LABEL[step])}</span>
                </li>
              ))}
            </ol>
            {current >= 0 && current < STEPS.length && (
              <p className="text-xs text-muted-foreground tabular-nums">{t('setup.stepOf', { step: current + 1, count: STEPS.length })}</p>
            )}
          </div>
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
