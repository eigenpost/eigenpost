/**
 * Settings → DNS: how this server's DNS stands, as a page. The header says which provider publishes the
 * records (or Manual) with Connect or Change provider, and Disconnect in its ⋯; a band sums the records in
 * place, the zones and the certificates; then every zone with its zone file, and the certificates. The connect
 * dialog checks a provider's settings (saving nothing) before they can be saved.
 */
import { useEffect, useId, useState } from 'react'
import { Link, useLocation } from 'react-router'
import { AlertTriangleIcon, CheckIcon, GlobeIcon, XIcon, type LucideIcon } from 'lucide-react'
import { ApiError, checkDns, getDnsSummary, getSettings, resetSetting } from '@eigenpost/api'
import type { DnsCheck, DnsFields, DnsProvider, DnsSetting, DnsSettingUpdate, DnsTokenProblem, DnsWarning } from '@eigenpost/api/types'
import { Button } from '@eigenpost/ui/components/button'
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

  return (
    <Page width="form">
      <PageHeader
        title={t('admin.dns.page')}
        lead={t('admin.dns.lead')}
        badges={
          stored === null ? undefined : provider === null ? (
            <StatusBadge tone="neutral">{t('admin.dns.provider.manual')}</StatusBadge>
          ) : (
            <StatusBadge tone="good">{providerName(provider)}</StatusBadge>
          )
        }
        tools={
          provider === null ? undefined : (
            <RowMenu header label={t('admin.actionsFor', { name: t('admin.dns.page') })}>
              {offlineReason !== undefined ? (
                <UnavailableItem reason={offlineReason}>{t('admin.dns.disconnectEllipsis')}</UnavailableItem>
              ) : (
                <DropdownMenuItem variant="destructive" onClick={() => setDisconnecting(true)}>
                  {t('admin.dns.disconnectEllipsis')}
                </DropdownMenuItem>
              )}
            </RowMenu>
          )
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
            to="#zones"
            loading={!loaded}
            value={t('admin.dns.inPlaceOf', { inPlace: formatCount(inPlace), records: formatCount(records) })}
          />
          <StatusFact
            label={t('admin.dns.zones')}
            to="#zones"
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
            to="#certificates"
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
                  name: domains.data?.some((item) => item.domain === zone.zone) ? (
                    <Link
                      to={domainPath(zone.zone, 'checks')}
                      className="rounded-sm underline-offset-4 outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring"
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

      {stored !== null && <CertificatesCard connected={provider !== null} />}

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
  const [checkError, setCheckError] = useState<string | null>(null)
  const [field, setField] = useState<string | null>(null)
  const [moreOpen, setMoreOpen] = useState(false)

  /** A refusal in words, and the field it names marked. */
  const refusal = (err: unknown, fallback: TranslationKey) => {
    setField(err instanceof ApiError ? (err.field ?? null) : null)
    return err instanceof ApiError && err.code === 'dns_token_failed' && (err.problem === 'token' || err.problem === 'unreachable' || err.problem === 'no_zone')
      ? t(PROBLEM_TEXT[err.problem])
      : adminErrorText(err, fallback)
  }
  const { save, busy: saving, error: saveError, clearError } = useSettingSave('dns', t('admin.dns.title'), onSaved, (err) => refusal(err, 'admin.settings.saveFailed'))
  const busy = checking || saving
  const error = checkError ?? saveError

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
  const moreFields = kind.fields.filter((spec) => spec.more)
  const moreSet = moreFields.filter((spec) => (fields[spec.name] ?? spec.initial) !== spec.initial).length
  // A refused field under More options opens it.
  const moreShown = moreOpen || moreFields.some((spec) => field === `fields.${spec.name}`)
  const reason = offlineReason ?? (check === null ? t('admin.dns.checkFirst') : check.canWrite ? undefined : t('admin.dns.result.cantWrite'))

  /** Any edit makes the last check stale. */
  function edited() {
    setCheck(null)
    setCheckError(null)
    setField(null)
    clearError()
  }

  async function runCheck() {
    edited()
    setChecking(true)
    try {
      setCheck(await checkDns(body))
    } catch (err) {
      setCheckError(refusal(err, 'admin.dns.checkFailed'))
    } finally {
      setChecking(false)
    }
  }

  const fieldInput = (spec: (typeof PROVIDERS)[Provider]['fields'][number]) => (
    <div key={`${provider}-${spec.name}`} className="flex min-w-0 flex-col gap-1.5">
      <Label htmlFor={`${id}-fields.${spec.name}`}>{t(spec.label)}</Label>
      {spec.name === 'keyAlgorithm' ? (
        <Select
          value={fields[spec.name] ?? spec.initial}
          items={KEY_ALGORITHMS}
          disabled={busy}
          onValueChange={(next) => {
            if (typeof next !== 'string') return
            setFields((current) => ({ ...current, [spec.name]: next }))
            edited()
          }}
        >
          <SelectTrigger id={`${id}-fields.${spec.name}`} className="w-full" aria-invalid={field === `fields.${spec.name}`}>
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
          disabled={busy}
          aria-invalid={field === `fields.${spec.name}`}
          onChange={(event) => {
            const value = event.target.value
            setFields((current) => ({ ...current, [spec.name]: value }))
            edited()
          }}
        />
      )}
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
      <DialogContent className="sm:max-w-lg">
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
              disabled={busy}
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
            {kind.fields.filter((spec) => !spec.more).map(fieldInput)}
            <div className="flex min-w-0 flex-col gap-1.5">
              <Label htmlFor={`${id}-token`}>{t(kind.secret)}</Label>
              <Input
                id={`${id}-token`}
                type="password"
                autoComplete="off"
                spellCheck={false}
                value={token}
                disabled={busy}
                aria-invalid={field === 'token'}
                aria-describedby={keeps ? `${id}-token-set` : undefined}
                onChange={(event) => {
                  setToken(event.target.value)
                  edited()
                }}
              />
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
            {check !== null && (
              <ul className="flex flex-col gap-1.5 text-sm">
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
              </ul>
            )}
          </div>
          {error !== null && <Notice tone="danger">{error}</Notice>}
        </form>
        <DialogFooter>
          <CancelButton disabled={busy} />
          <UnavailableIf reason={offlineReason}>
            <Button type="button" variant="outline" disabled={busy} onClick={() => void runCheck()}>
              {checking ? t('admin.providers.checking') : t('admin.dns.check')}
            </Button>
          </UnavailableIf>
          <UnavailableIf reason={reason}>
            <Button type="submit" form={`${id}-form`} disabled={busy}>
              {saving ? t('admin.saving') : primary}
            </Button>
          </UnavailableIf>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
