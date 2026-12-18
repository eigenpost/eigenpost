/**
 * Settings → DNS: how this server's DNS stands, as a page. The header says which provider publishes the
 * records (or Manual) with Connect or Change provider, and Disconnect in its ⋯; a band sums the records in
 * place, the zones and the certificates; then every zone with its zone file. Certificates have a page of their own. The connect
 * dialog checks a provider's settings (saving nothing) before they can be saved.
 */
import { useEffect, useId, useRef, useState } from 'react'
import { Link, useLocation } from 'react-router'
import { AlertTriangleIcon, CheckIcon, GlobeIcon, XIcon, type LucideIcon } from 'lucide-react'
import { ApiError, checkDns, getDnsSummary, getSettings, resetSetting } from '@eigenpost/api'
import type { DnsCheck, DnsFields, DnsProvider, DnsSetting, DnsSettingUpdate, DnsTokenProblem, DnsWarning } from '@eigenpost/api/types'
import { Button } from '@eigenpost/ui/components/button'
import { Spinner } from '@eigenpost/ui/components/spinner'
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@eigenpost/ui/components/dialog'
import { DropdownMenuItem } from '@eigenpost/ui/components/dropdown-menu'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { Notice } from '@eigenpost/ui/components/notice'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@eigenpost/ui/components/select'
import { UnavailableIf } from '@eigenpost/ui/components/unavailable'
import { cn } from '@eigenpost/ui/lib/utils'
import { formatCount } from '@eigenpost/i18n/format-number'
import { AdminListSkeleton, AdminLoadError, CancelButton, ConfirmDialog, Page, PageHeader, SectionHeading, StatusBadge } from '@/sections/admin-shared'
import { ZoneFileButton } from '@/sections/domain-health'
import { CertificatesCard } from '@/sections/settings-certificates'
import { StatusBand, StatusFact } from '@/sections/page-parts'
import { MoreOptions } from '@/brand-fields'
import { useSettingSave } from '@/sections/settings-save'
import { EntryList, EntryName } from '@/sections/access-rows'
import { RowMenu, UnavailableItem } from '@/data-table'
import { domainPath, useDomains } from '@/domains-state'
import { useOfflineReason } from '@/offline'
import { formatDay } from '@/format'
import { adminErrorText, useAdminLoad } from '@/use-admin'
import { useT, type TranslationKey } from '@/i18n'

const NO_DNS: DnsSetting = { provider: '', fields: {}, tokenSet: false, zones: [], warnings: [] }

type Provider = Exclude<DnsProvider, ''>

const KEY_ALGORITHMS = ['hmac-sha256', 'hmac-sha512', 'hmac-sha384', 'hmac-sha224', 'hmac-sha1'].map((value) => ({ value, label: value }))

/** Each provider's brand, plain fields with their defaults, and what its one secret is called. The one
 * without a brand is any other provider that takes RFC 2136 updates. */
const PROVIDERS: Record<Provider, { brand?: string; fields: Array<{ name: string; label: TranslationKey; initial: string; more?: true }>; secret: TranslationKey; secretSet: TranslationKey }> = {
  cloudflare: { brand: 'Cloudflare', fields: [], secret: 'admin.dns.token', secretSet: 'admin.dns.tokenSet' },
  hetzner: { brand: 'Hetzner Cloud', fields: [], secret: 'admin.dns.token', secretSet: 'admin.dns.tokenSet' },
  route53: {
    brand: 'Amazon Route 53',
    fields: [
      { name: 'accessKeyId', label: 'admin.dns.field.accessKeyId', initial: '' },
      { name: 'region', label: 'admin.dns.field.region', initial: 'us-east-1', more: true },
    ],
    secret: 'admin.dns.secretAccessKey',
    secretSet: 'admin.dns.keySet',
  },
  digitalocean: { brand: 'DigitalOcean', fields: [], secret: 'admin.dns.token', secretSet: 'admin.dns.tokenSet' },
  desec: { brand: 'deSEC', fields: [], secret: 'admin.dns.token', secretSet: 'admin.dns.tokenSet' },
  rfc2136: {
    fields: [
      { name: 'server', label: 'admin.dns.field.server', initial: '' },
      { name: 'keyName', label: 'admin.dns.field.keyName', initial: '' },
      { name: 'keyAlgorithm', label: 'admin.dns.field.keyAlgorithm', initial: 'hmac-sha256', more: true },
    ],
    secret: 'admin.dns.tsigKey',
    secretSet: 'admin.dns.keySet',
  },
}

const PROVIDER_ORDER = Object.keys(PROVIDERS) as Provider[]

function isProvider(value: unknown): value is Provider {
  return typeof value === 'string' && Object.hasOwn(PROVIDERS, value)
}

/** A provider's fields: the stored ones for the stored provider, else its defaults. */
function fieldsFor(provider: Provider, stored: DnsSetting): DnsFields {
  return Object.fromEntries(
    PROVIDERS[provider].fields.map((field) => [field.name, (provider === stored.provider ? stored.fields[field.name] : undefined) ?? field.initial]),
  )
}

const PROBLEM_TEXT = {
  token: 'admin.dns.problem.token',
  unreachable: 'admin.dns.problem.unreachable',
  no_zone: 'admin.dns.problem.noZone',
} as const satisfies Record<DnsTokenProblem, TranslationKey>

const WARNING_TEXT = {
  more_zones: 'admin.dns.warning.moreZones',
  more_than_dns: 'admin.dns.warning.moreThanDns',
} as const satisfies Record<DnsWarning, TranslationKey>

/** A provider's name: its brand, or "RFC 2136" for any other (the long label is the picker's). */
function useProviderName(): (provider: Provider) => string {
  const t = useT()
  return (provider) => PROVIDERS[provider].brand ?? t('admin.dns.provider.rfc2136Short')
}

export function DnsSettingsSection() {
  const t = useT()
  const providerName = useProviderName()
  const offlineReason = useOfflineReason()
  const domains = useDomains()
  const settings = useAdminLoad(getSettings)
  const summary = useAdminLoad(getDnsSummary)
  const [connecting, setConnecting] = useState(0)
  const [dialogOpen, setDialogOpen] = useState(false)
  const [disconnecting, setDisconnecting] = useState(false)
  const { hash, key } = useLocation()
  const stored = settings.data === null ? null : (settings.data.dns?.value ?? NO_DNS)
  const provider = stored !== null && isProvider(stored.provider) ? stored.provider : null
  const zones = summary.data?.zones ?? []
  const summaryProvider = summary.data !== null && isProvider(summary.data.provider) ? summary.data.provider : null
  const reloadSettings = settings.reload
  const reloadSummary = summary.reload
  const reload = () => {
    reloadSettings()
    reloadSummary()
  }

  // A fact on the band links to its section here; the router doesn't scroll to it.
  const loaded = summary.data !== null
  useEffect(() => {
    if (hash !== '') document.getElementById(hash.slice(1))?.scrollIntoView({ block: 'start' })
  }, [hash, key, loaded])

  const handled = (zone: string) => provider !== null && (stored?.zones ?? []).includes(zone)
  const records = zones.reduce((sum, zone) => sum + zone.records, 0)
  const inPlace = zones.reduce((sum, zone) => sum + zone.inPlace, 0)
  const certificates = summary.data?.certificates
  const summaryFailed = summary.error !== null && summary.data === null
  const isDomain = (zone: string) => domains.data?.some((item) => item.domain === zone) === true
  // One zone short of records: the facts about records go straight to that domain's DNS tab.
  const short = zones.filter((zone) => zone.inPlace < zone.records)
  const recordsTo = short.length === 1 && short[0] !== undefined && isDomain(short[0].zone) ? domainPath(short[0].zone, 'dns') : '#zones'

  return (
    <Page width="wide">
      <PageHeader
        title={t('admin.page.dnsProvider')}
        lead={t('admin.dns.lead')}
        badges={
          stored === null ? undefined : provider === null ? (
            <StatusBadge tone="neutral">{t('admin.dns.provider.manual')}</StatusBadge>
          ) : (
            <StatusBadge tone="good">{providerName(provider)}</StatusBadge>
          )
        }
        tools={
          <RowMenu header label={t('admin.actionsFor', { name: t('admin.dns.page') })}>
            {provider === null || offlineReason !== undefined ? (
              <UnavailableItem reason={offlineReason ?? t('admin.dns.nothingConnected')}>{t('admin.dns.disconnectEllipsis')}</UnavailableItem>
            ) : (
              <DropdownMenuItem variant="destructive" onClick={() => setDisconnecting(true)}>
                {t('admin.dns.disconnectEllipsis')}
              </DropdownMenuItem>
            )}
          </RowMenu>
        }
      >
        <Button
          type="button"
          disabled={stored === null}
          onClick={() => {
            setConnecting((round) => round + 1)
            setDialogOpen(true)
          }}
        >
          {provider === null ? t('admin.dns.connect') : t('admin.dns.change')}
        </Button>
      </PageHeader>

      {settings.error !== null && <AdminLoadError error={settings.error} fallback="admin.settings.loadFailed" onRetry={reloadSettings} />}

      {summaryFailed ? (
        <AdminLoadError error={summary.error} fallback="admin.dns.zonesLoadFailed" onRetry={reloadSummary} />
      ) : (
        <StatusBand label={t('admin.dns.statusLabel')} className="@sm:grid-cols-3 @3xl:grid-cols-3">
          <StatusFact
            label={t('admin.dns.recordsInPlace')}
            to={recordsTo}
            loading={!loaded}
            value={
              inPlace < records ? (
                <StatusBadge tone="warning">{t('admin.dns.inPlaceOf', { inPlace: formatCount(inPlace), records: formatCount(records) })}</StatusBadge>
              ) : (
                t('admin.dns.inPlaceOf', { inPlace: formatCount(inPlace), records: formatCount(records) })
              )
            }
          />
          <StatusFact
            label={t('admin.dns.zones')}
            to={recordsTo}
            loading={!loaded}
            value={formatCount(zones.length)}
            detail={
              summaryProvider === null
                ? undefined
                : t('admin.dns.zonesThrough', { count: zones.filter((zone) => handled(zone.zone)).length, provider: providerName(summaryProvider) })
            }
          />
          <StatusFact
            label={t('admin.certificates.title')}
            to="/certificates"
            loading={!loaded}
            value={summaryProvider === null ? '—' : formatCount(certificates?.count ?? 0)}
            detail={
              summaryProvider === null
                ? t('admin.certificates.needsProvider')
                : certificates?.nextExpiry
                  ? t('admin.dns.nextExpiry', { date: formatDay(certificates.nextExpiry) })
                  : undefined
            }
          />
        </StatusBand>
      )}

      {!summaryFailed && (
        <section aria-labelledby="zones" className="flex flex-col gap-3">
          <SectionHeading id="zones" title={t('admin.dns.zones')} count={loaded ? formatCount(zones.length) : undefined} />
          {!loaded || stored === null ? (
            <AdminListSkeleton rows={2} />
          ) : (
            <EntryList
              title={t('admin.dns.zones')}
              labelledBy="zones"
              entries={zones.map((zone) => {
                const detail = t('admin.dns.inPlaceDetail', { inPlace: formatCount(zone.inPlace), records: formatCount(zone.records) })
                return {
                  key: zone.zone,
                  label: zone.zone,
                  name: isDomain(zone.zone) ? (
                    <Link
                      to={domainPath(zone.zone, 'dns')}
                      className="rounded-sm underline underline-offset-4 outline-none focus-visible:ring-2 focus-visible:ring-ring"
                    >
                      <EntryName match={zone.zone} />
                    </Link>
                  ) : (
                    <EntryName match={zone.zone} />
                  ),
                  detail: zone.inPlace < zone.records ? <StatusBadge tone="warning">{detail}</StatusBadge> : <span className="tabular-nums">{detail}</span>,
                  icon: GlobeIcon,
                  fixed: (
                    <span className="flex shrink-0 flex-wrap items-center justify-end gap-2">
                      {provider !== null && handled(zone.zone) ? (
                        <StatusBadge tone="good">{providerName(provider)}</StatusBadge>
                      ) : (
                        <StatusBadge tone="neutral">{t('admin.dns.provider.manual')}</StatusBadge>
                      )}
                      <ZoneFileButton zone={zone.zone} label={t('admin.dns.zoneFileFor', { zone: zone.zone })} />
                    </span>
                  ),
                }
              })}
              empty={t('admin.dns.noZones')}
              disabled={false}
              // Every row's action is its download; nothing on it is removed.
              onRemove={() => undefined}
            />
          )}
        </section>
      )}

      {stored !== null && (
        <ConnectDialog
          key={connecting}
          open={dialogOpen}
          stored={stored}
          onClose={() => setDialogOpen(false)}
          onSaved={() => {
            setDialogOpen(false)
            reload()
          }}
        />
      )}
      <ConfirmDialog
        open={disconnecting}
        title={t('admin.dns.disconnectTitle', { provider: provider === null ? '' : providerName(provider) })}
        body={t('admin.dns.disconnectBody')}
        confirm={t('admin.dns.disconnect')}
        failed="admin.dns.disconnectFailed"
        onConfirm={async () => {
          await resetSetting('dns')
          reload()
        }}
        onClose={() => setDisconnecting(false)}
      />
    </Page>
  )
}

/** Certificates, ordered through the DNS provider: its own page, needing a provider to order any. */
export function CertificatesSection() {
  const t = useT()
  const settings = useAdminLoad(getSettings)
  const provider = settings.data?.dns?.value.provider
  return (
    <Page width="form">
      <PageHeader title={t('admin.certificates.title')} lead={t('admin.certificates.description')} />
      {settings.error !== null && <AdminLoadError error={settings.error} fallback="admin.settings.loadFailed" onRetry={settings.reload} />}
      {settings.data !== null && <CertificatesCard connected={isProvider(provider)} />}
    </Page>
  )
}

/** One line of a check's result: its mark in its tone, and the words. */
function ResultLine({ tone, children }: { tone: 'good' | 'bad' | 'warning'; children: string }) {
  const Icon: LucideIcon = tone === 'good' ? CheckIcon : tone === 'bad' ? XIcon : AlertTriangleIcon
  return (
    <li className="flex items-start gap-2">
      <Icon aria-hidden="true" className={cn('mt-0.5 size-4 shrink-0', tone === 'good' ? 'text-success' : tone === 'bad' ? 'text-destructive' : 'text-warning')} />
      <span className="min-w-0 break-words">{children}</span>
    </li>
  )
}

/** A refused check or save: in words, the field it names, and whether it is the provider's answer (a result line). */
interface Refusal {
  text: string
  field: string | null
  problem: boolean
}

/**
 * Connecting a provider, or changing it: the provider, its fields and secret, Check (which saves nothing), then
 * the save, which waits for a check of exactly what is in the fields. For the stored provider the secret may
 * stay empty, keeping the stored one.
 */
function ConnectDialog({ open, stored, onClose, onSaved }: { open: boolean; stored: DnsSetting; onClose: () => void; onSaved: () => void }) {
  const t = useT()
  const id = useId()
  const providerName = useProviderName()
  const offlineReason = useOfflineReason()
  const connected = isProvider(stored.provider)
  const [provider, setProvider] = useState<Provider>(isProvider(stored.provider) ? stored.provider : 'cloudflare')
  const [fields, setFields] = useState<DnsFields>(() => fieldsFor(provider, stored))
  const [token, setToken] = useState('')
  const [check, setCheck] = useState<DnsCheck | null>(null)
  const [checking, setChecking] = useState(false)
  const [refused, setRefused] = useState<Refusal | null>(null)
  const [moreOpen, setMoreOpen] = useState(false)
  // Each edit is a new round: a check answered for an earlier one is dropped.
  const round = useRef(0)

  const refusal = (err: unknown, fallback: TranslationKey) => {
    const problem: DnsTokenProblem | null =
      err instanceof ApiError && err.code === 'dns_token_failed' && (err.problem === 'token' || err.problem === 'unreachable' || err.problem === 'no_zone')
        ? err.problem
        : null
    const text = problem === null ? adminErrorText(err, fallback) : t(PROBLEM_TEXT[problem])
    setRefused({ text, field: err instanceof ApiError ? (err.field ?? null) : null, problem: problem !== null })
    return text
  }
  const { save, busy: saving } = useSettingSave('dns', t('admin.dns.title'), onSaved, (err) => refusal(err, 'admin.settings.saveFailed'))
  const busy = checking || saving
  const field = refused?.field ?? null

  // A refused field takes the focus once it is marked.
  useEffect(() => {
    if (field !== null) document.getElementById(`${id}-${field}`)?.focus()
  }, [field, id])

  const kind = PROVIDERS[provider]
  const keeps = provider === stored.provider && stored.tokenSet
  const body: DnsSettingUpdate = {
    provider,
    fields: Object.fromEntries(Object.entries(fields).map(([name, value]) => [name, value.trim()])),
    ...(token.trim() === '' ? {} : { token: token.trim() }),
  }
  const plainFields = kind.fields.filter((spec) => !spec.more)
  const moreFields = kind.fields.filter((spec) => spec.more)
  const moreSet = moreFields.filter((spec) => (fields[spec.name] ?? spec.initial) !== spec.initial).length
  // A refused field under More options opens it.
  const moreShown = moreOpen || moreFields.some((spec) => field === `fields.${spec.name}`)
  // A refusal naming one of the inputs is said under it; any other one under the fields.
  const fieldShown = field !== null && (field === 'token' || kind.fields.some((spec) => field === `fields.${spec.name}`))
  const reason = offlineReason ?? refused?.text ?? (check === null ? t('admin.dns.checkFirst') : check.canWrite ? undefined : t('admin.dns.result.cantWrite'))

  /** Any edit makes the last check stale. */
  function edited() {
    round.current += 1
    setCheck(null)
    setRefused(null)
  }

  async function runCheck() {
    edited()
    const asked = round.current
    setChecking(true)
    try {
      const result = await checkDns(body)
      if (round.current === asked) setCheck(result)
    } catch (err) {
      if (round.current === asked) refusal(err, 'admin.dns.checkFailed')
    } finally {
      setChecking(false)
    }
  }

  /** The refusal under the input it names, tied to it. */
  const fieldError = (name: string) =>
    field === name && refused !== null ? (
      <p id={`${id}-error`} className="text-sm text-destructive">
        {refused.text}
      </p>
    ) : null
  const describedBy = (name: string, ...ids: string[]) => [...(field === name ? [`${id}-error`] : []), ...ids].join(' ') || undefined

  const fieldInput = (spec: (typeof PROVIDERS)[Provider]['fields'][number]) => (
    <div key={`${provider}-${spec.name}`} className="flex min-w-0 flex-col gap-1.5">
      <Label htmlFor={`${id}-fields.${spec.name}`}>{t(spec.label)}</Label>
      {spec.name === 'keyAlgorithm' ? (
        <Select
          value={fields[spec.name] ?? spec.initial}
          items={KEY_ALGORITHMS}
          disabled={saving}
          onValueChange={(next) => {
            if (typeof next !== 'string') return
            setFields((current) => ({ ...current, [spec.name]: next }))
            edited()
          }}
        >
          <SelectTrigger
            id={`${id}-fields.${spec.name}`}
            className="w-full"
            aria-invalid={field === `fields.${spec.name}`}
            aria-describedby={describedBy(`fields.${spec.name}`)}
          >
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {KEY_ALGORITHMS.map((choice) => (
              <SelectItem key={choice.value} value={choice.value}>
                {choice.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      ) : (
        <Input
          id={`${id}-fields.${spec.name}`}
          dir="ltr"
          autoComplete="off"
          spellCheck={false}
          value={fields[spec.name] ?? ''}
          disabled={saving}
          aria-invalid={field === `fields.${spec.name}`}
          aria-describedby={describedBy(`fields.${spec.name}`)}
          onChange={(event) => {
            const value = event.target.value
            setFields((current) => ({ ...current, [spec.name]: value }))
            edited()
          }}
        />
      )}
      {fieldError(`fields.${spec.name}`)}
    </div>
  )

  const providerItems = PROVIDER_ORDER.map((value) => ({ value, label: PROVIDERS[value].brand ?? t('admin.dns.provider.rfc2136') }))
  const primary = !connected ? t('admin.dns.connectAction') : provider !== stored.provider ? t('admin.dns.switchTo', { provider: providerName(provider) }) : t('admin.save')

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next && !busy) onClose()
      }}
    >
      {/* Anchored to the top: the dialog's height changes with the provider, and it shouldn't jump. */}
      <DialogContent aria-modal="true" className="top-[10dvh] translate-y-0 sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>{connected ? t('admin.dns.change') : t('admin.dns.connect')}</DialogTitle>
        </DialogHeader>
        <form
          id={`${id}-form`}
          noValidate
          className="flex max-h-[65dvh] flex-col gap-4 overflow-y-auto px-0.5"
          onSubmit={(event) => {
            event.preventDefault()
            if (busy) return
            // Enter checks until a check allows the save.
            if (reason === undefined) void save(body)
            else if (offlineReason === undefined) void runCheck()
          }}
        >
          <div className="flex min-w-0 flex-col gap-1.5">
            <Label htmlFor={`${id}-provider`}>{t('admin.dns.provider')}</Label>
            <Select
              value={provider}
              items={providerItems}
              disabled={saving}
              onValueChange={(next) => {
                if (!isProvider(next) || next === provider) return
                setProvider(next)
                setFields(fieldsFor(next, stored))
                setToken('')
                edited()
              }}
            >
              <SelectTrigger id={`${id}-provider`} className="w-full">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {providerItems.map((choice) => (
                  <SelectItem key={choice.value} value={choice.value}>
                    {choice.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
          <div className="grid gap-4 sm:grid-cols-2">
            {plainFields.map(fieldInput)}
            <div className={cn('flex min-w-0 flex-col gap-1.5', plainFields.length === 0 && 'sm:col-span-2')}>
              <Label htmlFor={`${id}-token`}>{t(kind.secret)}</Label>
              <Input
                id={`${id}-token`}
                type="password"
                autoComplete="off"
                spellCheck={false}
                value={token}
                disabled={saving}
                aria-invalid={field === 'token'}
                aria-describedby={describedBy('token', ...(keeps ? [`${id}-token-set`] : []))}
                onChange={(event) => {
                  setToken(event.target.value)
                  edited()
                }}
              />
              {fieldError('token')}
              {keeps && (
                <p id={`${id}-token-set`} className="text-xs text-muted-foreground">
                  {t(kind.secretSet)}
                </p>
              )}
            </div>
          </div>
          {moreFields.length > 0 && (
            <MoreOptions id={`${id}-more`} open={moreShown} onOpenChange={setMoreOpen} count={moreSet}>
              <div className="grid gap-4 sm:grid-cols-2">{moreFields.map(fieldInput)}</div>
            </MoreOptions>
          )}
          <div role="status">
            {(check !== null || refused?.problem === true) && (
              <ul className="flex flex-col gap-1.5 text-sm">
                {refused?.problem === true && <ResultLine tone="bad">{refused.text}</ResultLine>}
                {check !== null && (
                  <>
                    <ResultLine tone="good">{t('admin.dns.result.tokenWorks')}</ResultLine>
                    {check.zones.flatMap((zone) =>
                      zone.domains.map((domain) => (
                        <ResultLine key={`reaches-${domain}`} tone="good">
                          {t('admin.dns.result.reaches', { domain })}
                        </ResultLine>
                      )),
                    )}
                    {check.missing.map((domain) => (
                      <ResultLine key={`missing-${domain}`} tone="warning">
                        {t('admin.dns.result.noZone', { domain })}
                      </ResultLine>
                    ))}
                    {check.canWrite ? (
                      <ResultLine tone="good">{t('admin.dns.result.canWrite')}</ResultLine>
                    ) : (
                      <ResultLine tone="bad">
                        {check.writeProblem ? t('admin.dns.result.cantWriteBecause', { problem: check.writeProblem }) : t('admin.dns.result.cantWrite')}
                      </ResultLine>
                    )}
                    {check.warnings.map((warning) => (
                      <ResultLine key={warning} tone="warning">
                        {t(WARNING_TEXT[warning])}
                      </ResultLine>
                    ))}
                  </>
                )}
              </ul>
            )}
          </div>
          {refused !== null && !refused.problem && !fieldShown && <Notice tone="danger">{refused.text}</Notice>}
        </form>
        <DialogFooter>
          <CancelButton disabled={busy} />
          <UnavailableIf reason={offlineReason}>
            {/* Not disabled while checking: the focus stays on it through the check. */}
            <Button
              type="button"
              variant="outline"
              aria-disabled={busy || undefined}
              aria-busy={checking || undefined}
              onClick={() => {
                if (!busy) void runCheck()
              }}
            >
              {checking && <Spinner data-icon="inline-start" />}
              {checking ? t('admin.providers.checking') : t('admin.dns.check')}
            </Button>
          </UnavailableIf>
          <UnavailableIf reason={reason}>
            <Button type="submit" form={`${id}-form`} aria-disabled={busy || undefined} aria-busy={saving || undefined}>
              {saving && <Spinner data-icon="inline-start" />}
              {saving ? t('admin.saving') : primary}
            </Button>
          </UnavailableIf>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
