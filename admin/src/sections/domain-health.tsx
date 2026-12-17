/**
 * A domain's DNS health as a list of things to fix: each failing area in one plain line and the mail
 * server's own text folded behind Details; what passed folds into one line. Its records are its DNS tab's:
 * every record the domain needs, MX, SPF, DKIM and DMARC first, each marked by how its area's check went.
 * With a DNS provider connected, the records come from its zone instead, each published, wrong, missing or
 * manual, with Fix and Fix all. Either way the zone's records download as a zone file from the tab's header.
 */
import { useCallback, useState, type ReactNode } from 'react'
import { DownloadIcon } from 'lucide-react'
import { dnsZoneFileUrl, downloadAuthorizedFile, fixDomainDns, getDomainDns, getDomainRecords } from '@eigenpost/api'
import type { DnsRecord, DnsRecordState, DomainCheck, DomainDns } from '@eigenpost/api/types'
import { REQUIRED, failing, noDnsProvider, type CheckState } from '@/sections/domain-checks'
import { Button } from '@eigenpost/ui/components/button'
import { Notice } from '@eigenpost/ui/components/notice'
import { UnavailableIf } from '@eigenpost/ui/components/unavailable'
import { useNotify } from '@eigenpost/ui/lib/notify'
import { cn } from '@eigenpost/ui/lib/utils'
import { AdminListSkeleton, ConfirmDialog, CopyButton, Disclosure, PageHeader, SectionHeading, StatusBadge, type StatusTone } from '@/sections/admin-shared'
import { orderRecordLines, parseRecordLine, recordRank, withoutTrailingDot, type RecordLine } from '@/dns-record'
import { useOfflineReason } from '@/offline'
import { adminErrorText, useAdminLoad } from '@/use-admin'
import { formatCount } from '@eigenpost/i18n/format-number'
import { useT, type Translate, type TranslationKey } from '@/i18n'
import { FRAME } from '@/frame'

/** The check areas by their key in the answer, in people's words; an unknown key shows as sent. */
const AREA_NAMES: Record<string, TranslationKey> = {
  dnssec: 'admin.area.dnssec',
  reverse_dns: 'admin.area.ipRev',
  mx: 'admin.area.mx',
  tls: 'admin.area.tls',
  dane: 'admin.area.dane',
  spf: 'admin.area.spf',
  dkim: 'admin.area.dkim',
  dmarc: 'admin.area.dmarc',
  host_tls_rpt: 'admin.area.hostTlsRpt',
  domain_tls_rpt: 'admin.area.domainTlsRpt',
  mta_sts: 'admin.area.mtaSts',
  srv: 'admin.area.srv',
  autoconfig: 'admin.area.autoconfig',
  autodiscover: 'admin.area.autodiscover',
}

function areaName(area: string, t: Translate): string {
  const key = AREA_NAMES[area]
  return key === undefined ? area : t(key)
}

/** Areas that are one or more DNS records; the rest are about the server (its TLS, its address). */
const RECORD_AREAS = new Set(['mx', 'spf', 'dkim', 'dmarc', 'host_tls_rpt', 'domain_tls_rpt', 'mta_sts', 'srv', 'autoconfig', 'autodiscover'])

// The mail server words a missing record this way; anything else is a record that is there but wrong.
const MISSING = /no such host|no .*record|not found|nxdomain|not configured/i

/** One line in Eigenpost's words for what is wrong with an area, from the server's own text. */
function problemLine(check: DomainCheck, t: Translate): string {
  const name = areaName(check.area, t)
  if (!failing(check)) return t('admin.health.warning', { area: name })
  if (RECORD_AREAS.has(check.area)) {
    return check.errors.some((line) => MISSING.test(line)) ? t('admin.health.missing', { area: name }) : t('admin.health.wrong', { area: name })
  }
  switch (check.area) {
    case 'reverse_dns':
      return t('admin.health.reverseDns')
    case 'tls':
      return t('admin.health.tls')
    case 'dnssec':
      return t('admin.health.dnssec')
    case 'dane':
      return t('admin.health.dane')
    default:
      return t('admin.health.failing', { area: name })
  }
}

/** The checks, what fails first. */
export function DomainHealth({ state, status }: { state: CheckState; status?: ReactNode }) {
  const t = useT()
  const checks = state.data?.checks ?? []
  const checking = state.checking
  // Skeletons only while there is no result at all yet.
  const nothingYet = state.data === null || (state.data.checkedAt === null && checks.length === 0)
  // Required problems first, then the optional ones, then warnings; what passed folds into one line.
  const problems = [
    ...checks.filter((check) => failing(check) && REQUIRED.has(check.area)),
    ...checks.filter((check) => failing(check) && !REQUIRED.has(check.area)),
  ]
  const warnings = checks.filter((check) => !failing(check) && check.warnings.length > 0)
  const passed = checks.filter((check) => !failing(check) && check.warnings.length === 0)
  const okCount = checks.length - problems.length

  return (
    <section className="flex flex-col gap-3" aria-labelledby="domain-checks" aria-busy={checking}>
      <SectionHeading
        id="domain-checks"
        title={t('admin.health.title')}
        count={checks.length > 0 ? t('admin.health.passedOf', { passed: formatCount(okCount), total: formatCount(checks.length) }) : undefined}
      >
        {status}
      </SectionHeading>
      {state.error !== null && <Notice tone="danger">{adminErrorText(state.error, 'admin.records.checkFailed')}</Notice>}
      {nothingYet && checking && state.error === null && <AdminListSkeleton rows={3} />}
      {checks.length > 0 && (
        <ul className={`${FRAME} flex flex-col divide-y`}>
          {[...problems, ...warnings].map((check) => (
            <CheckRow key={check.area} check={check} />
          ))}
          {passed.length > 0 && (
            <li className="px-3 py-2">
              <Disclosure label={t('admin.health.passed', { count: passed.length })}>
                <ul className="flex flex-wrap gap-1.5 pb-1">
                  {passed.map((check) => (
                    <li key={check.area}>
                      <StatusBadge tone="good">{areaName(check.area, t)}</StatusBadge>
                    </li>
                  ))}
                </ul>
              </Disclosure>
            </li>
          )}
        </ul>
      )}
    </section>
  )
}

/** The DNS tab's header; its actions are the records' own. */
function DnsHeader({ children }: { children: ReactNode }) {
  const t = useT()
  return (
    <PageHeader title={t('admin.page.records')} lead={t('admin.dns.domainLead')}>
      {children}
    </PageHeader>
  )
}

/** Until the domain's DNSSEC check is clean, the mail server lists no TLSA record for it: DANE waits for DNSSEC. */
function DaneNotice({ checks }: { checks: DomainCheck[] }) {
  const t = useT()
  const dnssec = checks.find((check) => check.area === 'dnssec')
  if (dnssec === undefined || (!failing(dnssec) && dnssec.warnings.length === 0)) return null
  return <Notice tone="neutral">{t('admin.dns.daneNeedsDnssec')}</Notice>
}

/** The DNS tab: every record the domain needs, from the DNS provider's zone with Fix when one is connected, else to copy by hand. */
export function DomainRecords({ domain, checks }: { domain: string; checks: DomainCheck[] }) {
  const t = useT()
  const load = useCallback(() => getDomainRecords(domain), [domain])
  const records = useAdminLoad(load)
  const loadDns = useCallback(() => getDomainDns(domain), [domain])
  const dns = useAdminLoad(loadDns)
  // Until the provider's answer is in, it isn't known which list shows.
  const dnsSettled = dns.data !== null || dns.error !== null
  const parsed = (records.data?.records ?? []).map((line) => parseRecordLine(line, domain)).filter((line) => line !== null)
  const lines = orderRecordLines(parsed, domain)

  if (dns.data !== null) return <ProviderRecords key={`${domain}-${dns.loadedAt?.getTime()}`} domain={domain} loaded={dns.data} checks={checks} />
  return (
    <>
      <DnsHeader>
        {/* Without a provider the server finds the zone itself; the domain names it. */}
        <ZoneFileButton zone={domain} disabled={!dnsSettled} />
      </DnsHeader>
      <section className="flex flex-col gap-3" aria-label={t('admin.records.title')}>
        <DaneNotice checks={checks} />
        {dns.error !== null && !noDnsProvider(dns.error) && (
          <Notice
            tone="danger"
            action={
              <Button type="button" variant="outline" size="sm" onClick={dns.reload}>
                {t('admin.retry')}
              </Button>
            }
          >
            {adminErrorText(dns.error, 'admin.dns.loadFailed')}
          </Notice>
        )}
        {records.error !== null && (
          <Notice
            tone="danger"
            action={
              <Button type="button" variant="outline" size="sm" onClick={records.reload}>
                {t('admin.retry')}
              </Button>
            }
          >
            {adminErrorText(records.error, 'admin.records.loadFailed')}
          </Notice>
        )}
        {(!dnsSettled || (records.data === null && records.error === null)) && <AdminListSkeleton rows={1} />}
        {dnsSettled && records.data !== null && <RecordTable lines={lines} checks={checks} />}
      </section>
    </>
  )
}

/** The zone's records as a BIND zone file, to import at any DNS host. */
export function ZoneFileButton({ zone, disabled = false, label }: { zone: string; disabled?: boolean; label?: string }) {
  const t = useT()
  const notify = useNotify()
  const offlineReason = useOfflineReason()
  const [busy, setBusy] = useState(false)
  return (
    <UnavailableIf reason={offlineReason}>
      <Button
        type="button"
        variant="outline"
        size="sm"
        disabled={disabled || busy}
        aria-label={label}
        onClick={async () => {
          setBusy(true)
          try {
            await downloadAuthorizedFile(dnsZoneFileUrl(zone), `${zone}.zone`)
          } catch (err) {
            notify({ tone: 'danger', text: adminErrorText(err, 'admin.dns.zoneFileFailed') })
          } finally {
            setBusy(false)
          }
        }}
      >
        <DownloadIcon data-icon="inline-start" />
        {t('admin.dns.zoneFile')}
      </Button>
    </UnavailableIf>
  )
}

function CheckRow({ check }: { check: DomainCheck }) {
  const t = useT()
  const bad = failing(check)
  const required = REQUIRED.has(check.area)
  const tone: StatusTone = bad ? (required ? 'bad' : 'warning') : 'warning'
  const word = bad ? (required ? t('admin.health.failingWord') : t('admin.health.optionalWord')) : t('admin.health.warningWord')
  const serverText = [...check.errors, ...check.warnings, ...check.instructions]
  return (
    <li className="flex flex-col gap-2 px-3 py-3">
      <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
        <span className="w-28 shrink-0 text-sm font-medium">{areaName(check.area, t)}</span>
        <StatusBadge tone={tone}>{word}</StatusBadge>
        <span className="min-w-0 flex-1 text-sm">{problemLine(check, t)}</span>
      </div>
      {serverText.length > 0 && (
        <Disclosure label={t('admin.health.details')}>
          <div className="flex flex-col gap-2 rounded-md bg-muted/50 p-2.5">
            {serverText.map((line, index) => (
              <p key={index} dir="ltr" className="font-mono text-xs break-words whitespace-pre-wrap text-muted-foreground">
                {line}
              </p>
            ))}
          </div>
        </Disclosure>
      )}
    </li>
  )
}

const RECORD_COLUMNS = '@3xl:grid-cols-[3.5rem_minmax(0,2fr)_minmax(0,3fr)]'

/** Records to copy into the DNS host's form: a signing key's, and an admin host's in setup and Settings. */
export function RecordList({ lines }: { lines: Array<Extract<RecordLine, { kind: 'record' }>> }) {
  return (
    <ul className="flex flex-col gap-1">
      {lines.map((line, index) => (
        <li key={index} className={cn('grid gap-x-3 gap-y-1 rounded-md bg-muted/50 py-1.5 ps-2.5 pe-1 @3xl:items-start', RECORD_COLUMNS)}>
          <RecordFields line={line} />
        </li>
      ))}
    </ul>
  )
}

function RecordFields({ line }: { line: Extract<RecordLine, { kind: 'record' }> }) {
  const t = useT()
  return (
    <>
      <RecordField label={t('admin.records.type')}>
        <code dir="ltr" className="py-1 font-mono text-xs font-medium">
          {line.type}
        </code>
      </RecordField>
      <RecordField label={t('admin.records.name')}>
        <CopyValue text={line.name} label={t('admin.records.copyName', { type: line.type })} />
      </RecordField>
      <RecordField label={t('admin.records.value')}>
        <CopyValue text={line.value} label={t('admin.records.copyValue', { type: line.type })} />
      </RecordField>
    </>
  )
}

/** A value and its Copy right after it, on its last line when it wraps. */
function CopyValue({ text, label }: { text: string; label: string }) {
  return (
    <p className="min-w-0 py-1 text-xs">
      <code dir="ltr" className="font-mono break-all whitespace-pre-wrap">
        {text}
      </code>
      {/* The negative margin keeps the button from heightening the line it ends. */}
      <CopyButton text={text} label={label} className="-my-1.5 ms-1 align-middle" />
    </p>
  )
}

/** One field of a record; where the page is narrow the fields stack, each with its label. */
function RecordField({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="flex min-w-0 flex-col @3xl:flex-row @3xl:items-start @3xl:gap-1">
      <span className="text-xs text-muted-foreground @3xl:sr-only">{label}</span>
      <div className="flex min-w-0 items-start gap-1">{children}</div>
    </div>
  )
}

const TABLE_COLUMNS = '@3xl:grid-cols-[3.5rem_minmax(0,2fr)_minmax(0,3fr)_6rem]'

/** Every record the domain needs, each with how its area's check went. */
function RecordTable({ lines, checks }: { lines: RecordLine[]; checks: DomainCheck[] }) {
  const t = useT()
  const byArea = new Map(checks.map((check) => [check.area, check]))
  return (
    <div className="flex flex-col gap-1">
      <div aria-hidden="true" className={cn('hidden gap-x-3 px-2.5 text-xs font-medium text-muted-foreground @3xl:grid', TABLE_COLUMNS)}>
        <span>{t('admin.records.type')}</span>
        <span>{t('admin.records.name')}</span>
        <span>{t('admin.records.value')}</span>
        <span>{t('admin.records.check')}</span>
      </div>
      <ul className="flex flex-col gap-1">
        {lines.map((line, index) => {
          if (line.kind === 'comment') {
            return (
              <li key={index} className="px-2.5 py-1 text-xs break-words text-muted-foreground">
                {line.text}
              </li>
            )
          }
          if (line.kind === 'raw') {
            return (
              <li key={index} className="rounded-md bg-muted/50 py-1.5 ps-2.5 pe-1">
                <CopyValue text={line.text} label={t('admin.records.copy')} />
              </li>
            )
          }
          const check = line.area === null ? undefined : byArea.get(line.area)
          return (
            <li key={index} className={cn('grid gap-x-3 gap-y-1 rounded-md bg-muted/50 py-1.5 ps-2.5 pe-1 @3xl:items-start', TABLE_COLUMNS)}>
              <RecordFields line={line} />
              <RecordField label={t('admin.records.check')}>
                {check === undefined ? (
                  <span className="py-1 text-xs text-muted-foreground">–</span>
                ) : failing(check) ? (
                  <span className="py-0.5">
                    <StatusBadge tone={REQUIRED.has(check.area) ? 'bad' : 'warning'}>{t('admin.records.missing')}</StatusBadge>
                  </span>
                ) : (
                  <span className="py-0.5">
                    <StatusBadge tone="good">{t('admin.records.ok')}</StatusBadge>
                  </span>
                )}
              </RecordField>
            </li>
          )
        })}
      </ul>
    </div>
  )
}

const STATE_BADGE = {
  published: { tone: 'good', word: 'admin.dns.state.published' },
  wrong: { tone: 'bad', word: 'admin.dns.state.wrong' },
  missing: { tone: 'warning', word: 'admin.records.missing' },
  manual: { tone: 'neutral', word: 'admin.dns.state.manual' },
} as const satisfies Record<DnsRecordState, { tone: StatusTone; word: TranslationKey }>

const PROVIDER_COLUMNS = '@3xl:grid-cols-[3.5rem_minmax(0,2fr)_minmax(0,3fr)_6rem_4rem]'

/** `TXT _dmarc.example.com: v=DMARC1; p=none` for each value a fix deletes. */
function replacedText(records: readonly DnsRecord[]): string {
  return records.flatMap((record) => record.found.map((value) => `${record.type} ${withoutTrailingDot(record.name)}: ${value}`)).join(', ')
}

/**
 * The records from the provider's zone. Fix adds a missing record at once; a wrong one, and Fix all, are
 * confirmed first, naming each value they delete.
 */
function ProviderRecords({ domain, loaded, checks }: { domain: string; loaded: DomainDns; checks: DomainCheck[] }) {
  const t = useT()
  const notify = useNotify()
  const offlineReason = useOfflineReason()
  // A fix's answer shows at once; a fresh load mounts this anew.
  const [answer, setAnswer] = useState<DomainDns>(loaded)
  const [fixing, setFixing] = useState<string | null>(null)
  const [confirming, setConfirming] = useState<DnsRecord | 'all' | null>(null)
  const rank = (record: DnsRecord) => recordRank(record.name, record.type, record.value, domain)
  const records = answer.records.toSorted((a, b) => rank(a) - rank(b))
  const fixable = records.filter((record) => record.state === 'wrong' || record.state === 'missing')
  const published = records.filter((record) => record.state === 'published').length
  const keyOf = (record: DnsRecord) => `${record.type} ${record.name} ${record.value}`

  async function fix(record: DnsRecord | null) {
    const next = await fixDomainDns(domain, record === null ? null : { name: record.name, type: record.type })
    setAnswer(next)
  }

  async function fixMissing(record: DnsRecord) {
    const startedAt = Date.now()
    setFixing(keyOf(record))
    try {
      await fix(record)
      notify({ tone: 'success', text: t('admin.dns.fixed'), startedAt })
    } catch (err) {
      notify({ tone: 'danger', text: adminErrorText(err, 'admin.dns.fixFailed'), startedAt })
    } finally {
      setFixing(null)
    }
  }

  // What needs doing first; the published ones fold away, as passed checks do.
  const attention = records.filter((record) => record.state !== 'published')
  const done = records.filter((record) => record.state === 'published')
  const row = (record: DnsRecord) => {
            const badge = STATE_BADGE[record.state]
            const key = keyOf(record)
            return (
              <li key={key} className={cn('grid gap-x-3 gap-y-1 rounded-md bg-muted/50 py-1.5 ps-2.5 pe-1 @3xl:items-start', PROVIDER_COLUMNS)}>
                <RecordFields line={{ kind: 'record', name: withoutTrailingDot(record.name), type: record.type, value: record.value, area: null }} />
                <RecordField label={t('admin.dns.state')}>
                  <span className="py-0.5">
                    <StatusBadge tone={badge.tone}>{t(badge.word)}</StatusBadge>
                  </span>
                </RecordField>
                <div className="flex items-start">
                  {(record.state === 'wrong' || record.state === 'missing') && (
                    <UnavailableIf reason={offlineReason}>
                      <Button
                        type="button"
                        variant="outline"
                        size="xs"
                        disabled={fixing !== null}
                        aria-label={t('admin.dns.fixRecord', { type: record.type, name: withoutTrailingDot(record.name) })}
                        onClick={() => (record.state === 'wrong' ? setConfirming(record) : void fixMissing(record))}
                      >
                        {fixing === key ? t('admin.dns.fixing') : t('admin.dns.fix')}
                      </Button>
                    </UnavailableIf>
                  )}
                </div>
                {record.state === 'wrong' && record.found.length > 0 && (
                  <div className="flex min-w-0 flex-wrap items-baseline gap-x-2 gap-y-1 @3xl:col-span-full">
                    <span className="text-xs text-muted-foreground">{t('admin.dns.found')}</span>
                    {record.found.map((value) => (
                      <code key={value} dir="ltr" className="min-w-0 font-mono text-xs break-all">
                        {value}
                      </code>
                    ))}
                  </div>
                )}
              </li>
            )
  }

  const replaced = confirming === null ? [] : (confirming === 'all' ? fixable : [confirming]).filter((record) => record.state === 'wrong')

  return (
    <>
      <DnsHeader>
        {records.length > 0 && (
          <span className="text-xs text-muted-foreground tabular-nums">
            {t('admin.dns.publishedOf', { published: formatCount(published), total: formatCount(records.length) })}
          </span>
        )}
        <ZoneFileButton zone={withoutTrailingDot(answer.zone)} />
        {fixable.length > 0 && (
          <UnavailableIf reason={offlineReason}>
            <Button type="button" variant="outline" size="sm" disabled={fixing !== null} onClick={() => setConfirming('all')}>
              {t('admin.dns.fixAll')}
            </Button>
          </UnavailableIf>
        )}
      </DnsHeader>
      <section className="flex flex-col gap-3" aria-label={t('admin.records.title')}>
        <DaneNotice checks={checks} />
        <div className="flex flex-col gap-1">
          <div aria-hidden="true" className={cn('hidden gap-x-3 px-2.5 text-xs font-medium text-muted-foreground @3xl:grid', PROVIDER_COLUMNS)}>
            <span>{t('admin.records.type')}</span>
            <span>{t('admin.records.name')}</span>
            <span>{t('admin.records.value')}</span>
            <span>{t('admin.dns.state')}</span>
          </div>
          {attention.length > 0 && <ul className="flex flex-col gap-1">{attention.map(row)}</ul>}
          {done.length > 0 && (
            <Disclosure label={t('admin.dns.publishedCount', { count: done.length })} defaultOpen={attention.length === 0}>
              <ul className="flex flex-col gap-1">{done.map(row)}</ul>
            </Disclosure>
          )}
        </div>
        <ConfirmDialog
          open={confirming !== null}
          title={
            confirming === 'all' || confirming === null
              ? t('admin.dns.fixAllTitle')
              : t('admin.dns.fixTitle', { type: confirming.type, name: withoutTrailingDot(confirming.name) })
          }
          body={replaced.length > 0 ? t('admin.dns.replaces', { records: replacedText(replaced) }) : undefined}
          confirm={confirming === 'all' ? t('admin.dns.fixAll') : t('admin.dns.fix')}
          destructive={replaced.length > 0}
          failed="admin.dns.fixFailed"
          onConfirm={async () => {
            if (confirming === null) return
            await fix(confirming === 'all' ? null : confirming)
            notify({ tone: 'success', text: t('admin.dns.fixed') })
          }}
          onClose={() => setConfirming(null)}
        />
      </section>
    </>
  )
}
