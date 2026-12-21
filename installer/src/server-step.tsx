/**
 * Which mail server Eigenpost works with. The one Eigenpost installed is found on its own and taken with
 * one click. Otherwise an existing server, found from its mail domain as the webmail finds servers,
 * or by its IMAP and SMTP addresses; either way it is reached before setup goes on, and the one that
 * can't be reached is named.
 */
import { useEffect, useId, useRef, useState, type FormEvent } from 'react'
import { CircleCheckIcon, ServerIcon } from 'lucide-react'
import { ApiError, setupServer } from '@eigenpost/api'
import type { MailServerPart, SetupServerRequest, SetupServerResult, ServerEndpoint } from '@eigenpost/api/types'
import { Button } from '@eigenpost/ui/components/button'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { Notice } from '@eigenpost/ui/components/notice'
import { Segmented } from '@eigenpost/ui/components/segmented'
import { StatusBadge } from '@eigenpost/ui/components/status-badge'
import { EndpointFields, EndpointText } from '@eigenpost/session/server-fields'
import { PART_NAME, emptyEndpoint, endpointComplete } from '@eigenpost/session/server-endpoint'
import { isHostName } from '@/names'
import { SetupActions, SetupShell } from '@/setup-shell'
import { setupErrorText } from '@/setup-errors'
import { useT } from '@/i18n'

const FRAME = 'overflow-hidden rounded-xl border'

type Mode = 'domain' | 'addresses'

interface Failure {
  text: string
  which: MailServerPart | null
}

export function ServerStep({
  bundled,
  interrupted,
  onDone,
}: {
  bundled: boolean
  interrupted: (err: unknown) => boolean
  onDone: () => void
}) {
  const t = useT()
  const [busy, setBusy] = useState(false)
  const [failure, setFailure] = useState<Failure | null>(null)
  const [found, setFound] = useState<SetupServerResult | null>(null)

  /** Sends the choice; what was reached, or `null` when it wasn't. */
  async function choose(request: SetupServerRequest): Promise<SetupServerResult | null> {
    setBusy(true)
    setFailure(null)
    setFound(null)
    try {
      const result = await setupServer(request)
      setFound(result)
      return result
    } catch (err) {
      // A domain that discovery finds nothing for answers 404 too, which otherwise means setup is over.
      if ('domain' in request && err instanceof ApiError && err.status === 404 && err.code === 'not_found') {
        setFailure({ text: t('setup.server.notFound'), which: null })
      } else if (interrupted(err)) return null
      else if (err instanceof ApiError && err.code === 'mail_server_unreachable') {
        const which = err.which === 'smtp' || err.which === 'sieve' ? err.which : 'imap'
        setFailure({ text: t('setup.server.unreachable', { server: t(PART_NAME[which]) }), which })
      } else setFailure({ text: setupErrorText(err, 'setup.server.failed'), which: null })
      return null
    } finally {
      setBusy(false)
    }
  }

  if (bundled) {
    // Continue sends the choice; after a failure the same button tries again.
    return (
      <SetupShell screen="server" title={t('setup.step.server')}>
        <div className="flex flex-col gap-4">
          <div className={`${FRAME} flex items-center gap-3 px-3 py-3`}>
            <ServerIcon aria-hidden="true" className="size-4 shrink-0 text-muted-foreground" />
            <span className="min-w-0 flex-1 text-sm font-medium">{t('setup.server.bundled')}</span>
            <StatusBadge tone="good">{t('setup.server.found')}</StatusBadge>
          </div>
          {failure !== null && <Notice tone="danger">{failure.text}</Notice>}
          <SetupActions>
            <Button type="button" disabled={busy} onClick={() => void choose({ kind: 'bundled' }).then((result) => result !== null && onDone())}>
              {busy ? t('setup.checking') : t('setup.continue')}
            </Button>
          </SetupActions>
        </div>
      </SetupShell>
    )
  }

  return (
    <ExistingServer
      busy={busy}
      failure={failure}
      found={found}
      onChoose={choose}
      onClear={() => setFound(null)}
      onReset={() => {
        setFound(null)
        setFailure(null)
      }}
      onDone={onDone}
    />
  )
}

function ExistingServer({
  busy,
  failure,
  found,
  onChoose,
  onClear,
  onReset,
  onDone,
}: {
  busy: boolean
  failure: Failure | null
  found: SetupServerResult | null
  onChoose: (request: SetupServerRequest) => Promise<SetupServerResult | null>
  onClear: () => void
  /** A new way of finding the server: what the last attempt found or failed on no longer applies. */
  onReset: () => void
  onDone: () => void
}) {
  const t = useT()
  const id = useId()
  const [mode, setMode] = useState<Mode>('domain')
  const [domain, setDomain] = useState('')
  const [domainError, setDomainError] = useState<string | null>(null)
  const [imap, setImap] = useState<ServerEndpoint>(() => emptyEndpoint('imap'))
  const [smtp, setSmtp] = useState<ServerEndpoint>(() => emptyEndpoint('smtp'))
  const domainInput = useRef<HTMLInputElement>(null)

  // After a failed attempt, focus goes to the field to fix rather than falling to the page.
  useEffect(() => {
    if (failure === null) return
    if (mode === 'domain') domainInput.current?.focus()
    else if (failure.which === 'imap' || failure.which === 'smtp') document.getElementById(`${id}-${failure.which}-host`)?.focus()
  }, [failure, mode, id])

  const request: SetupServerRequest = mode === 'domain' ? { kind: 'existing', domain: domain.trim().toLowerCase() } : { kind: 'existing', imap, smtp }

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (found !== null) {
      onDone()
      return
    }
    if (mode === 'domain' && !isHostName(domain.trim().toLowerCase())) {
      setDomainError(t('setup.server.domainInvalid'))
      domainInput.current?.focus()
      return
    }
    void onChoose(request).then((result) => {
      // What was reached may differ from what was typed (a port or security the server moved to):
      // the fields show what is saved.
      if (result === null || mode !== 'addresses') return
      setImap(result.imap)
      setSmtp(result.smtp)
    })
  }

  const ready = mode === 'domain' ? domain.trim() !== '' : endpointComplete(imap) && endpointComplete(smtp)

  return (
    <SetupShell screen="server" title={t('setup.step.server')}>
      <form className="flex flex-col gap-4" noValidate onSubmit={submit}>
        <Segmented
          label={t('setup.server.findBy')}
          value={mode}
          options={[
            { value: 'domain', label: t('setup.server.byDomain') },
            { value: 'addresses', label: t('setup.server.byAddress') },
          ]}
          onChange={(next) => {
            setMode(next)
            setDomainError(null)
            onReset()
          }}
        />

        {mode === 'domain' ? (
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={`${id}-domain`}>{t('setup.server.domain')}</Label>
            <Input
              ref={domainInput}
              id={`${id}-domain`}
              dir="ltr"
              autoFocus
              autoComplete="off"
              autoCapitalize="none"
              spellCheck={false}
              value={domain}
              aria-invalid={domainError !== null || failure !== null}
              aria-describedby={domainError !== null ? `${id}-domain-error` : failure !== null ? `${id}-failure` : undefined}
              onChange={(event) => {
                setDomain(event.target.value)
                setDomainError(null)
                onClear()
              }}
            />
            {domainError !== null && (
              <p id={`${id}-domain-error`} role="alert" className="text-sm text-destructive">
                {domainError}
              </p>
            )}
          </div>
        ) : (
          <>
            <EndpointFields
              id={`${id}-imap`}
              describedBy={`${id}-failure`}
              part="imap"
              value={imap}
              invalid={failure?.which === 'imap'}
              onChange={(next) => {
                setImap(next)
                onClear()
              }}
            />
            <EndpointFields
              id={`${id}-smtp`}
              describedBy={`${id}-failure`}
              part="smtp"
              value={smtp}
              invalid={failure?.which === 'smtp'}
              onChange={(next) => {
                setSmtp(next)
                onClear()
              }}
            />
          </>
        )}

        {/* The way-on button tries again; the failure needs no button of its own. */}
        {failure !== null && (
          <div id={`${id}-failure`}>
            <Notice tone="danger">{failure.text}</Notice>
          </div>
        )}

        {found !== null && <FoundServer found={found} />}

        <SetupActions>
          {found === null ? (
            <Button type="submit" disabled={busy || !ready}>
              {busy ? t('setup.checking') : mode === 'domain' ? t('setup.server.find') : t('setup.server.test')}
            </Button>
          ) : (
            <Button type="submit">{t('setup.continue')}</Button>
          )}
        </SetupActions>
      </form>
    </SetupShell>
  )
}

/** The servers reached, each on its line, announced once as they arrive. */
function FoundServer({ found }: { found: SetupServerResult }) {
  const t = useT()
  const rows: Array<{ part: MailServerPart; endpoint: ServerEndpoint | null }> = [
    { part: 'imap', endpoint: found.imap },
    { part: 'smtp', endpoint: found.smtp },
    { part: 'sieve', endpoint: found.sieve },
  ]
  return (
    <div role="status">
      <ul aria-label={t('setup.server.reached')} className={`${FRAME} flex flex-col divide-y text-sm`}>
        {rows.map(({ part, endpoint }) => (
          <li key={part} className="flex min-w-0 items-center gap-3 px-3 py-2">
            <span className="w-12 shrink-0 font-medium">{t(PART_NAME[part])}</span>
            {endpoint === null ? (
              <span className="min-w-0 flex-1 text-muted-foreground">{t('setup.server.none')}</span>
            ) : (
              <>
                <EndpointText endpoint={endpoint} className="flex-1 text-xs" />
                <CircleCheckIcon role="img" aria-label={t('setup.server.reached')} className="size-4 shrink-0 text-success" />
              </>
            )}
          </li>
        ))}
      </ul>
    </div>
  )
}
