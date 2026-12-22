/**
 * Setup, one screen at a time, resuming at the one the install stopped at: the code (entered unseen when
 * the setup link carries it); on a server with nothing installed what runs, its names, their addresses and
 * the install; then, at the admin app's address, the mail server, the first administrator and what the
 * server is for, then Ready. The server says which screen is next, so nothing is kept here but going back.
 */
import { useCallback, useEffect, useState } from 'react'
import { enterSetupCode, getSetup, setupServer } from '@eigenpost/api'
import type { InstallAnswers, SetupResult, SetupState } from '@eigenpost/api/types'
import { Button } from '@eigenpost/ui/components/button'
import { PageSpinner } from '@eigenpost/ui/components/spinner'
import { AddressesStep } from '@/addresses-step'
import { AdministratorStep } from '@/administrator-step'
import { BundledContext } from '@/bundled'
import { CodeStep } from '@/code-step'
import { InstallStep } from '@/install-step'
import { NamesStep } from '@/names-step'
import { PurposeStep } from '@/purpose-step'
import { ReadyStep } from '@/ready-step'
import { RunStep } from '@/run-step'
import { ServerStep } from '@/server-step'
import { codeErrorText, isSetupOver, needsCode } from '@/setup-errors'
import { useT } from '@/i18n'

/** The code a setup link carries, read once and taken out of the address. */
function takeLinkCode(): string {
  const url = new URL(window.location.href)
  const code = url.searchParams.get('code') ?? ''
  if (code !== '') {
    url.searchParams.delete('code')
    window.history.replaceState(null, '', url)
  }
  return code
}

/** Setup ended without this page: the admin app answers here. */
const elsewhere = (): SetupResult => ({ admin: window.location.origin, webmail: null })

type View =
  | { name: 'loading' }
  | { name: 'failed' }
  | { name: 'step'; setup: SetupState; error: string | null }
  | { name: 'ready'; result: SetupResult }

export function App() {
  const t = useT()
  const [code] = useState(takeLinkCode)
  const [view, setView] = useState<View>({ name: 'loading' })
  const [again, setAgain] = useState(false)
  /** What to run, chosen but not sent yet: its names go with it. `null` shows that question. */
  const [kind, setKind] = useState<InstallAnswers['kind'] | null>(null)

  /** Asks where setup is and shows that screen, entering the link's code first when it needs one. */
  const load = useCallback(async (link: string) => {
    let error: string | null = null
    try {
      let setup = await getSetup()
      if (setup.step === 'code' && link !== '') {
        try {
          await enterSetupCode(link)
          setup = await getSetup()
        } catch (err) {
          if (isSetupOver(err)) throw err
          error = codeErrorText(err)
        }
      }
      // The mail server Eigenpost installed is the one: nothing to ask. If it doesn't answer, its screen says so.
      if (setup.step === 'server' && setup.bundled) {
        try {
          await setupServer({ kind: 'bundled' })
          setup = await getSetup()
        } catch (err) {
          if (isSetupOver(err)) throw err
          console.warn('The mail server on this machine did not answer', err)
        }
      }
      setView(setup.needed ? { name: 'step', setup, error } : { name: 'ready', result: elsewhere() })
    } catch (err) {
      if (isSetupOver(err)) {
        setView({ name: 'ready', result: elsewhere() })
        return
      }
      console.warn('Could not ask how far setup is', err)
      setView({ name: 'failed' })
    }
  }, [])

  useEffect(() => {
    void load(code)
  }, [load, code])

  switch (view.name) {
    case 'loading':
      return <PageSpinner />
    case 'failed':
      return (
        <div className="flex h-app flex-col items-center justify-center gap-4" role="alert">
          <p className="text-sm text-muted-foreground">{t('auth.session.unreachable')}</p>
          <Button
            variant="outline"
            onClick={() => {
              setView({ name: 'loading' })
              void load(code)
            }}
          >
            {t('auth.session.retry')}
          </Button>
        </div>
      )
    case 'ready':
      return <ReadyStep result={view.result} />
  }

  const { setup, error } = view
  const show = (step: SetupState['step']) => setView({ name: 'step', setup: { ...setup, step }, error: null })
  const next = () => void load('')
  /** Ends a screen whose call says setup moved on without it; true when it did. */
  const interrupted = (err: unknown): boolean => {
    if (isSetupOver(err)) {
      setView({ name: 'ready', result: elsewhere() })
      return true
    }
    if (needsCode(err)) {
      setAgain(true)
      show('code')
      return true
    }
    return false
  }

  const before = setup.before
  const chosen = before?.answers ?? null
  switch (setup.step) {
    case 'choose':
      return kind === null ? (
        <RunStep initial={chosen?.kind ?? null} portsTaken={before?.portsTaken === true} onDone={setKind} />
      ) : (
        <NamesStep
          kind={kind}
          initial={chosen?.kind === kind ? chosen : null}
          askPublicIP={before?.private === true}
          interrupted={interrupted}
          onDone={next}
          onBack={() => setKind(null)}
        />
      )
    case 'addresses':
      return (
        <AddressesStep
          interrupted={interrupted}
          onDone={next}
          onBack={() => {
            setKind(chosen?.kind ?? null)
            show('choose')
          }}
        />
      )
    case 'install':
      return <InstallStep interrupted={interrupted} />
    case 'code':
      return <CodeStep initialCode={again ? '' : code} initialError={error} notice={again ? t('setup.code.again') : null} onEntered={next} onOver={() => setView({ name: 'ready', result: elsewhere() })} />
    case 'server':
      return <ServerStep bundled={setup.bundled} interrupted={interrupted} onDone={next} />
    case 'administrator':
      return (
        <BundledContext value={setup.bundled}>
          <AdministratorStep
            bundled={setup.bundled}
            passwordMinLength={setup.passwordMinLength}
            interrupted={interrupted}
            onDone={next}
            onBack={setup.bundled ? null : () => show('server')}
          />
        </BundledContext>
      )
    case 'signin':
      return (
        <BundledContext value={setup.bundled}>
          <PurposeStep domain={setup.domain} interrupted={interrupted} onDone={(result) => setView({ name: 'ready', result })} />
        </BundledContext>
      )
    case 'done':
      return <ReadyStep result={elsewhere()} />
  }
}
