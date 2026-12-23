/**
 * The first administrator. On the mail server Eigenpost installed, a new mailbox with its password (typed
 * twice, as everywhere a password is chosen); on an existing server, signing in with a mailbox there.
 * They sign in to the admin app themselves once setup is done. Where the server's shortest password is known,
 * the field says so and a shorter one is caught before it is sent.
 */
import { useEffect, useId, useState, type FormEvent } from 'react'
import { ApiError, setupAdministrator } from '@eigenpost/api'
import { Button } from '@eigenpost/ui/components/button'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { Notice } from '@eigenpost/ui/components/notice'
import { SetupActions, SetupShell } from '@/setup-shell'
import { setupErrorText } from '@/setup-errors'
import { isAddress } from '@/names'
import { useT } from '@/i18n'

type Field = 'address' | 'password' | 'repeat' | 'form'

export function AdministratorStep({
  bundled,
  initialAddress,
  passwordMinLength,
  interrupted,
  onDone,
  onBack,
}: {
  bundled: boolean
  /** The address the setup link carried, "" for none. */
  initialAddress: string
  /** The shortest password the server takes; `null` when unknown. */
  passwordMinLength: number | null
  interrupted: (err: unknown) => boolean
  onDone: () => void
  /** `null` when the mail server was never asked about. */
  onBack: (() => void) | null
}) {
  const t = useT()
  const id = useId()
  const [address, setAddress] = useState(initialAddress)
  const [password, setPassword] = useState('')
  const [repeat, setRepeat] = useState('')
  const [error, setError] = useState<{ field: Field; text: string } | null>(null)
  const [busy, setBusy] = useState(false)

  // A failed submit puts focus on the field to fix, or on the form's own error, never on the page.
  useEffect(() => {
    if (error === null) return
    document.getElementById(error.field === 'form' ? `${id}-form-error` : `${id}-${error.field}`)?.focus()
  }, [error, id])

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const typed = address.trim().toLowerCase()
    if (!isAddress(typed)) {
      setError({ field: 'address', text: t('setup.administrator.addressInvalid') })
      return
    }
    if (password === '') {
      setError({ field: 'password', text: t('setup.administrator.passwordNeeded') })
      return
    }
    if (passwordMinLength !== null && [...password].length < passwordMinLength) {
      setError({ field: 'password', text: t('setup.administrator.passwordShort', { count: passwordMinLength }) })
      return
    }
    if (bundled && password !== repeat) {
      setError({ field: 'repeat', text: t('auth.errors.passwordsMismatch') })
      return
    }
    setBusy(true)
    setError(null)
    try {
      await setupAdministrator(typed, password)
      onDone()
    } catch (err) {
      setBusy(false)
      if (interrupted(err)) return
      if (err instanceof ApiError && err.code === 'password_rejected') setError({ field: 'password', text: err.message })
      else if (err instanceof ApiError && err.field === 'address') setError({ field: 'address', text: err.message })
      else if (err instanceof ApiError && err.code === 'invalid_credentials') setError({ field: 'form', text: t('auth.login.wrongCredentials') })
      else setError({ field: 'form', text: setupErrorText(err, 'setup.administrator.failed') })
    }
  }

  const describedBy = (field: Field) => (error?.field === field ? `${id}-${field}-error` : undefined)
  const fieldError = (field: Field) =>
    error?.field === field && (
      <p id={`${id}-${field}-error`} role="alert" className="text-sm text-destructive">
        {error.text}
      </p>
    )

  return (
    <SetupShell screen="administrator" title={bundled ? t('setup.administrator.title') : t('setup.administrator.signInTitle')}>
      <form className="flex flex-col gap-4" noValidate onSubmit={(event) => void handleSubmit(event)}>
        {error?.field === 'form' && (
          <div id={`${id}-form-error`} tabIndex={-1} className="outline-none">
            <Notice tone="danger">{error.text}</Notice>
          </div>
        )}
        <div className="flex flex-col gap-1.5">
          <Label htmlFor={`${id}-address`}>{t('setup.administrator.address')}</Label>
          <Input
            id={`${id}-address`}
            type="email"
            dir="ltr"
            autoFocus={initialAddress === ''}
            autoComplete={bundled ? 'off' : 'username'}
            autoCapitalize="none"
            spellCheck={false}
            value={address}
            aria-invalid={error?.field === 'address'}
            aria-describedby={describedBy('address')}
            onChange={(event) => setAddress(event.target.value)}
          />
          {fieldError('address')}
        </div>
        <div className="flex flex-col gap-1.5">
          <Label htmlFor={`${id}-password`}>
            {t('auth.fields.password')}
            {passwordMinLength !== null && (
              <span className="font-normal text-muted-foreground">{t('setup.administrator.minLength', { count: passwordMinLength })}</span>
            )}
          </Label>
          <Input
            id={`${id}-password`}
            type="password"
            autoFocus={initialAddress !== ''}
            autoComplete={bundled ? 'new-password' : 'current-password'}
            value={password}
            aria-invalid={error?.field === 'password'}
            aria-describedby={describedBy('password')}
            onChange={(event) => setPassword(event.target.value)}
          />
          {fieldError('password')}
        </div>
        {bundled && (
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={`${id}-repeat`}>{t('auth.invite.repeatPassword')}</Label>
            <Input
              id={`${id}-repeat`}
              type="password"
              autoComplete="new-password"
              value={repeat}
              aria-invalid={error?.field === 'repeat'}
              aria-describedby={describedBy('repeat')}
              onChange={(event) => setRepeat(event.target.value)}
            />
            {fieldError('repeat')}
          </div>
        )}
        <SetupActions
          back={
            onBack !== null && (
              <Button type="button" variant="ghost" disabled={busy} onClick={onBack}>
                {t('setup.back')}
              </Button>
            )
          }
        >
          <Button type="submit" disabled={busy}>
            {busy
              ? bundled
                ? t('setup.administrator.creating')
                : t('auth.actions.signingIn')
              : bundled
                ? t('setup.administrator.create')
                : t('auth.actions.signIn')}
          </Button>
        </SetupActions>
      </form>
    </SetupShell>
  )
}
