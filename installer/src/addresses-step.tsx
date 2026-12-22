/**
 * The records that lead the names to this server, watched until they do: set by hand, or by us with a DNS
 * provider's token, which the install then keeps for the mail records. Nothing is installed before.
 */
import { useCallback, useEffect, useId, useState, type FormEvent } from 'react'
import { CheckIcon, CircleCheckIcon, CopyIcon } from 'lucide-react'
import { ApiError, getInstallAddresses, publishInstallAddresses, startInstall } from '@eigenpost/api'
import type { DnsFields, DnsRecord, InstallAddresses } from '@eigenpost/api/types'
import { PROBLEM_TEXT, PROVIDERS, initialFields, type Provider } from '@eigenpost/session/dns-provider'
import { DnsFieldInput, DnsProviderSelect } from '@eigenpost/session/dns-provider-fields'
import { Button } from '@eigenpost/ui/components/button'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { Notice } from '@eigenpost/ui/components/notice'
import { Segmented } from '@eigenpost/ui/components/segmented'
import { Spinner } from '@eigenpost/ui/components/spinner'
import { StatusBadge } from '@eigenpost/ui/components/status-badge'
import { useCopyText } from '@eigenpost/ui/hooks/use-copy-text'
import { SetupActions, SetupShell } from '@/setup-shell'
import { setupErrorText } from '@/setup-errors'
import { useLatest } from '@/use-latest'
import { useT } from '@/i18n'

const LOOK_EVERY = 4000

export function AddressesStep({ interrupted, onDone, onBack }: { interrupted: (err: unknown) => boolean; onDone: () => void; onBack: () => void }) {
  const t = useT()
  const [how, setHow] = useState<'hand' | 'provider'>('hand')
  const [found, setFound] = useState<InstallAddresses | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const leave = useLatest(interrupted)

  useEffect(() => {
    let current = true
    let timer: ReturnType<typeof setTimeout>
    async function look() {
      try {
        const next = await getInstallAddresses()
        if (!current) return
        setFound(next)
        setError(null)
      } catch (err) {
        if (!current || leave.current(err)) return
        setError(setupErrorText(err, 'setup.addresses.failed'))
      }
      timer = setTimeout(() => void look(), LOOK_EVERY)
    }
    void look()
    return () => {
      current = false
      clearTimeout(timer)
    }
  }, [leave])

  async function install() {
    setBusy(true)
    setError(null)
    try {
      await startInstall()
      onDone()
    } catch (err) {
      setBusy(false)
      if (!interrupted(err)) setError(setupErrorText(err, 'setup.install.failed'))
    }
  }

  const ready = found?.ready === true
  return (
    <SetupShell screen="addresses" title={t('setup.step.addresses')}>
      <Segmented
        label={t('setup.addresses.how')}
        value={how}
        options={[
          { value: 'hand', label: t('setup.addresses.byHand') },
          { value: 'provider', label: t('setup.addresses.byProvider') },
        ]}
        onChange={setHow}
      />
      {/* Kept while hidden: a token typed isn't lost to a look at the other way. */}
      <div hidden={how !== 'provider'}>
        <ProviderForm wrong={found?.records.some((record) => record.state === 'wrong') === true} interrupted={interrupted} onSet={setFound} />
      </div>
      {found !== null && <Records records={found.records} />}
      {error !== null && <Notice tone="danger">{error}</Notice>}
      <p role="status" className="flex items-center gap-2 text-sm text-muted-foreground">
        {ready ? <CircleCheckIcon aria-hidden="true" className="size-4 shrink-0 text-success" /> : <Spinner />}
        {ready ? t('setup.addresses.ready') : t('setup.addresses.wait')}
      </p>
      <SetupActions
        back={
          <Button type="button" variant="ghost" disabled={busy} onClick={onBack}>
            {t('setup.back')}
          </Button>
        }
      >
        <Button type="button" disabled={busy || !ready} onClick={() => void install()}>
          {t('setup.step.install')}
        </Button>
      </SetupActions>
    </SetupShell>
  )
}

function Records({ records }: { records: DnsRecord[] }) {
  const t = useT()
  // A server also has an IPv6 address: its record may be left out, and the server then goes without.
  const hasIPv4 = records.some((record) => record.type === 'A')
  return (
    <ul className="flex flex-col divide-y overflow-hidden rounded-xl border">
      {records.map((record) => (
        <li key={`${record.name} ${record.type}`} className="flex min-w-0 flex-col gap-0.5 px-3 py-2">
          <div className="flex min-w-0 items-center gap-2">
            <Copyable text={record.name} label={t('setup.addresses.copyName', { type: record.type })} />
            <span className="ms-auto">
              {record.state === 'published' ? (
                <StatusBadge tone="good">{t('setup.addresses.set')}</StatusBadge>
              ) : record.state === 'wrong' ? (
                <StatusBadge tone="warning">{t('setup.addresses.elsewhere')}</StatusBadge>
              ) : (
                <StatusBadge tone="neutral">{hasIPv4 && record.type === 'AAAA' ? t('setup.addresses.optional') : t('setup.addresses.missing')}</StatusBadge>
              )}
            </span>
          </div>
          <div className="flex min-w-0 items-center gap-2">
            <span className="w-10 shrink-0 text-xs font-medium">{record.type}</span>
            <Copyable text={record.value} label={t('setup.addresses.copyValue', { type: record.type })} />
          </div>
          {record.state === 'wrong' && <p className="text-xs break-all text-muted-foreground">{t('setup.addresses.now', { addresses: record.found.join(', ') })}</p>}
        </li>
      ))}
    </ul>
  )
}

/** Text to paste at a DNS host, with a button that copies it and says so. */
function Copyable({ text, label }: { text: string; label: string }) {
  const copy = useCopyText()
  const [copied, setCopied] = useState(false)
  useEffect(() => {
    if (!copied) return
    const timer = setTimeout(() => setCopied(false), 2000)
    return () => clearTimeout(timer)
  }, [copied])
  return (
    <span className="flex min-w-0 items-center gap-1">
      <span dir="ltr" className="min-w-0 font-mono text-xs break-all">
        {text}
      </span>
      <Button type="button" variant="ghost" size="icon-xs" aria-label={label} onClick={() => void copy(text).then(setCopied)}>
        {copied ? <CheckIcon className="text-success" /> : <CopyIcon />}
      </Button>
    </span>
  )
}

function ProviderForm({ wrong, interrupted, onSet }: { wrong: boolean; interrupted: (err: unknown) => boolean; onSet: (found: InstallAddresses) => void }) {
  const t = useT()
  const id = useId()
  const [provider, setProvider] = useState<Provider>('cloudflare')
  const [fields, setFields] = useState<DnsFields>({})
  const [token, setToken] = useState('')
  const [error, setError] = useState<{ field: string | null; text: string } | null>(null)
  const [busy, setBusy] = useState(false)
  /** Whether these settings reached the provider: only then is there anything to replace. */
  const [reached, setReached] = useState(false)
  const field = error?.field ?? null

  useEffect(() => {
    if (field !== null) document.getElementById(`${id}-${field}`)?.focus()
  }, [field, id])

  const edited = useCallback(() => {
    setError(null)
    setReached(false)
  }, [])

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setBusy(true)
    setError(null)
    try {
      onSet(await publishInstallAddresses({ provider, fields, token: token.trim(), replace: reached && wrong }))
      setReached(true)
    } catch (err) {
      if (interrupted(err)) return
      if (err instanceof ApiError && err.code === 'dns_token_failed') {
        if (err.problem === 'token') setError({ field: 'token', text: t(PROBLEM_TEXT.token) })
        else if (err.problem === 'no_zone') setError({ field: 'token', text: t('setup.addresses.noZone') })
        else setError({ field: null, text: err.problem === 'unreachable' ? t(PROBLEM_TEXT.unreachable) : t('setup.addresses.notSet') })
      } else setError({ field: err instanceof ApiError ? (err.field ?? null) : null, text: setupErrorText(err, 'setup.addresses.notSet') })
    } finally {
      setBusy(false)
    }
  }

  const fieldError = (name: string) =>
    field === name && (
      <p id={`${id}-error`} role="alert" className="text-sm text-destructive">
        {error?.text}
      </p>
    )
  return (
    <form className="flex flex-col gap-4" noValidate onSubmit={(event) => void submit(event)}>
      <DnsProviderSelect
        id={`${id}-provider`}
        value={provider}
        disabled={busy}
        onChange={(next) => {
          setProvider(next)
          setFields(initialFields(next))
          setToken('')
          edited()
        }}
      />
      {PROVIDERS[provider].fields.map((spec) => (
        <DnsFieldInput
          key={spec.name}
          id={`${id}-fields.${spec.name}`}
          spec={spec}
          value={fields[spec.name] ?? ''}
          disabled={busy}
          invalid={field === `fields.${spec.name}`}
          describedBy={field === `fields.${spec.name}` ? `${id}-error` : undefined}
          onChange={(value) => {
            setFields((current) => ({ ...current, [spec.name]: value }))
            edited()
          }}
        >
          {fieldError(`fields.${spec.name}`)}
        </DnsFieldInput>
      ))}
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={`${id}-token`}>{t(PROVIDERS[provider].secret)}</Label>
        <Input
          id={`${id}-token`}
          type="password"
          autoComplete="off"
          spellCheck={false}
          value={token}
          disabled={busy}
          aria-invalid={field === 'token'}
          aria-describedby={field === 'token' ? `${id}-error` : undefined}
          onChange={(event) => {
            setToken(event.target.value)
            edited()
          }}
        />
        {fieldError('token')}
      </div>
      {error !== null && error.field === null && <Notice tone="danger">{error.text}</Notice>}
      <Button type="submit" variant="outline" className="self-start" disabled={busy || token.trim() === ''}>
        {busy && <Spinner data-icon="inline-start" />}
        {reached && wrong ? t('setup.addresses.replace') : t('setup.addresses.publish')}
      </Button>
    </form>
  )
}
