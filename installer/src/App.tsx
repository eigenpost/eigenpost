/**
 * Setup, one screen at a time, resuming at the one the install stopped at: the code (entered unseen when
 * the setup link carries it); on a server with nothing installed what runs, its names, their addresses and
 * the install; then, at the admin app's address, the mail server, the first administrator and who
 * can sign in, then Ready. The server says which screen is next, so nothing is kept here but going back.
 */
import { useCallback, useEffect, useState } from 'react'
import { enterSetupCode, getSetup, setupServer, setupSignIn } from '@eigenpost/api'
import type { InstallAnswers, SetupResult, SetupSignIn, SetupState } from '@eigenpost/api/types'
import { Button } from '@eigenpost/ui/components/button'
import { PageSpinner } from '@eigenpost/ui/components/spinner'
import { AddressesStep } from '@/addresses-step'
import { AdministratorStep } from '@/administrator-step'
import { BundledContext } from '@/bundled'
import { CodeStep } from '@/code-step'
import { InstallStep } from '@/install-step'
import { NamesStep } from '@/names-step'
import { SignInStep } from '@/sign-in-step'
import { ReadyStep } from '@/ready-step'
import { RunStep } from '@/run-step'
import { ServerStep } from '@/server-step'
import { codeErrorText, isSetupOver, needsCode, setupErrorText } from '@/setup-errors'
import { useT } from '@/i18n'

/** What a setup link carries, read once and taken out of the address: the code and, when `eigenpost setup`
 * was told them already, the administrator's address and who can sign in. */
function takeLink(): { code: string; admin: string; signIn: SetupSignIn | null } {
  const url = new URL(window.location.href)
  const take = (name: string) => {
    const value = url.searchParams.get(name) ?? ''
    url.searchParams.delete(name)
    return value
  }
  const link = { code: take('code'), admin: take('admin'), signIn: take('signin') }
  if (url.href !== window.location.href) window.history.replaceState(null, '', url)
  return { ...link, signIn: link.signIn === 'domains' || link.signIn === 'anyone' ? link.signIn : null }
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
  const [link] = useState(takeLink)
  const { code } = link
  const [view, setView] = useState<View>({ name: 'loading' })
  const [again, setAgain] = useState(false)
  /** What to run, chosen but not sent yet: its names go with it. `null` shows that question. */
  const [kind, setKind] = useState<InstallAnswers['kind'] | null>(null)

  /** Asks where setup is and shows that screen, entering the link's code first when it needs one. */
  const load = useCallback(async (enter: string) => {
    let error: string | null = null
    try {
      let setup = await getSetup()
      if (setup.step === 'code' && enter !== '') {
        try {
          await enterSetupCode(enter)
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
      // Answered before the link was made. Refused, its screen says why.
      if (setup.step === 'signin' && link.signIn !== null) {
        try {
          const result = await setupSignIn(link.signIn)
          setView({ name: 'ready', result })
          return
        } catch (err) {
          if (isSetupOver(err)) throw err
          error = setupErrorText(err, 'setup.signIn.failed')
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
  }, [link])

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
            initialAddress={link.admin}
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
          <SignInStep domain={setup.domain} initialError={error} interrupted={interrupted} onDone={(result) => setView({ name: 'ready', result })} />
        </BundledContext>
      )
    case 'done':
      return <ReadyStep result={elsewhere()} />
  }
}
