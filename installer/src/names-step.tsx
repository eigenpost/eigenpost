/**
 * The names the server goes by. The usual ones follow the domain (or the webmail's name) as it is typed,
 * until one is changed by hand.
 */
import { useEffect, useId, useState, type FormEvent } from 'react'
import { ApiError, setInstallAnswers } from '@eigenpost/api'
import type { InstallAnswers } from '@eigenpost/api/types'
import { Button } from '@eigenpost/ui/components/button'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { Notice } from '@eigenpost/ui/components/notice'
import { isHostName } from '@/names'
import { SetupActions, SetupShell } from '@/setup-shell'
import { setupErrorText } from '@/setup-errors'
import { useT, type TranslationKey } from '@/i18n'

type Field = 'domain' | 'mailHost' | 'webmailHost' | 'adminHost' | 'publicIP'
type Names = Record<Field, string>

const LABEL: Record<Field, TranslationKey> = {
  domain: 'setup.server.domain',
  mailHost: 'setup.names.mailHost',
  webmailHost: 'setup.names.webmailHost',
  adminHost: 'setup.names.adminHost',
  publicIP: 'setup.names.publicIP',
}

const clean = (value: string) => value.trim().toLowerCase().replace(/\.$/, '')

export function NamesStep({
  kind,
  initial,
  askPublicIP,
  interrupted,
  onDone,
  onBack,
}: {
  kind: InstallAnswers['kind']
  initial: InstallAnswers | null
  /** The server's own address is private, so the one the internet uses has to be said. */
  askPublicIP: boolean
  interrupted: (err: unknown) => boolean
  onDone: () => void
  onBack: () => void
}) {
  const t = useT()
  const id = useId()
  const [typed, setTyped] = useState<Partial<Names>>(() => ({ ...initial }))
  const [error, setError] = useState<{ field: Field | null; text: string } | null>(null)
  const [busy, setBusy] = useState(false)

  const domain = clean(typed.domain ?? '')
  const webmailHost = clean(typed.webmailHost ?? '')
  // webmail.example.com's domain, for the admin app's usual name.
  const parent = kind === 'mail' ? domain : webmailHost.slice(webmailHost.indexOf('.') + 1)
  const usual = (label: string) => (isHostName(parent) ? `${label}.${parent}` : '')
  const value: Names = {
    domain: typed.domain ?? '',
    mailHost: typed.mailHost ?? usual('mail'),
    webmailHost: typed.webmailHost ?? '',
    adminHost: typed.adminHost ?? usual('admin'),
    publicIP: typed.publicIP ?? '',
  }
  const names: Field[] = kind === 'mail' ? ['domain', 'mailHost', 'adminHost'] : ['webmailHost', 'adminHost']
  const fields: Field[] = askPublicIP ? [...names, 'publicIP'] : names

  const wrong = error?.field ?? null
  useEffect(() => {
    if (wrong !== null) document.getElementById(`${id}-${wrong}`)?.focus()
  }, [wrong, id, error])

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const bad = names.find((field) => !isHostName(clean(value[field])))
    if (bad !== undefined) {
      setError({ field: bad, text: t('setup.names.invalid') })
      return
    }
    const web = kind === 'mail' ? value.mailHost : value.webmailHost
    if (clean(web) === clean(value.adminHost)) {
      setError({ field: 'adminHost', text: t('setup.names.same') })
      return
    }
    setBusy(true)
    setError(null)
    try {
      await setInstallAnswers({
        kind,
        ...(kind === 'mail' ? { domain: clean(value.domain), mailHost: clean(value.mailHost) } : { webmailHost: clean(value.webmailHost) }),
        adminHost: clean(value.adminHost),
        ...(value.publicIP.trim() === '' ? {} : { publicIP: value.publicIP.trim() }),
      })
      onDone()
    } catch (err) {
      setBusy(false)
      if (interrupted(err)) return
      const field = err instanceof ApiError ? fields.find((name) => name === err.field) : undefined
      if (field === 'publicIP') setError({ field, text: t('setup.names.publicIPInvalid') })
      else if (field !== undefined) setError({ field, text: t('setup.names.invalid') })
      else setError({ field: null, text: setupErrorText(err, 'setup.names.failed') })
    }
  }

  return (
    <SetupShell screen="names" title={t('setup.step.names')}>
      <form className="flex flex-col gap-4" noValidate onSubmit={(event) => void submit(event)}>
        {error !== null && error.field === null && <Notice tone="danger">{error.text}</Notice>}
        {fields.map((field, index) => (
          <div key={field} className="flex flex-col gap-1.5">
            <Label htmlFor={`${id}-${field}`}>{t(LABEL[field])}</Label>
            <Input
              id={`${id}-${field}`}
              dir="ltr"
              autoFocus={index === 0}
              autoComplete="off"
              autoCapitalize="none"
              autoCorrect="off"
              spellCheck={false}
              placeholder={field === 'domain' ? 'example.com' : field === 'webmailHost' ? 'webmail.example.com' : undefined}
              value={value[field]}
              aria-invalid={wrong === field}
              aria-describedby={wrong === field ? `${id}-${field}-error` : field === 'publicIP' ? `${id}-publicIP-detail` : undefined}
              onChange={(event) => {
                setTyped((current) => ({ ...current, [field]: event.target.value }))
                setError(null)
              }}
            />
            {wrong === field && (
              <p id={`${id}-${field}-error`} role="alert" className="text-sm text-destructive">
                {error?.text}
              </p>
            )}
            {field === 'publicIP' && wrong !== field && (
              <p id={`${id}-publicIP-detail`} className="text-xs text-muted-foreground">
                {t('setup.names.publicIPDetail')}
              </p>
            )}
          </div>
        ))}
        <SetupActions
          back={
            <Button type="button" variant="ghost" disabled={busy} onClick={onBack}>
              {t('setup.back')}
            </Button>
          }
        >
          <Button type="submit" disabled={busy}>
            {busy ? t('setup.checking') : t('setup.continue')}
          </Button>
        </SetupActions>
      </form>
    </SetupShell>
  )
}
