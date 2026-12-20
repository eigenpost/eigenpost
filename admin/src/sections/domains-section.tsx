/**
 * The admin app's Domains page, the way into everything about one domain: every domain with how it
 * stands (from the stored check, filling in while the server checks), its mailboxes, brand, when it was
 * last checked and its catch-all. A domain opens its own pages under `/domains/:domain/`, in its own
 * sidebar. Its Health checks page shows the stored result at once with its age, what to fix and a link to
 * its records; Mail app settings is what a mail app needs. A domain
 * just added that a `servers` entry still sends to another server says so there, with the command that
 * removes the entry; the server answers that only when the domain is added.
 */
import { useCallback, useEffect, useId, useState, type FormEvent } from 'react'
import { Link, Navigate, Outlet, useLocation, useNavigate, useSearchParams } from 'react-router'
import { ArrowRightIcon, PlusIcon, RefreshCwIcon } from 'lucide-react'
import { Spinner } from '@eigenpost/ui/components/spinner'
import {
  addDomain,
  getClientSettings,
  listBrands,
  removeDomain,
  setDomainDisabled,
} from '@eigenpost/api'
import type { AddedDomain, AdminBrand, AdminDomain, ClientEndpoint } from '@eigenpost/api/types'
import { Button } from '@eigenpost/ui/components/button'
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@eigenpost/ui/components/dialog'
import { DropdownMenuItem, DropdownMenuSeparator } from '@eigenpost/ui/components/dropdown-menu'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { Notice } from '@eigenpost/ui/components/notice'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { UnavailableIf } from '@eigenpost/ui/components/unavailable'
import { useNotify } from '@eigenpost/ui/lib/notify'
import { cn } from '@eigenpost/ui/lib/utils'
import {
  Age,
  AdminListSkeleton,
  AdminLoadError,
  CancelButton,
  CopyButton,
  EmptyLine,
  Page,
  PageHeader,
  StatusBadge,
  TypeToConfirmDialog,
} from '@/sections/admin-shared'
import { DataCell, DataRow, DataTable, Pager, RowMenu, SearchField, UnavailableItem } from '@/data-table'
import { matches, usePaged } from '@/list-state'
import { DomainHealth } from '@/sections/domain-health'
import { domainStatus, useDomainCheck } from '@/sections/domain-checks'
import { adminErrorText, isNoServer, mailChangeErrorText, useAdminLoad } from '@/use-admin'
import { domainPath, useDomains, useRouteDomain } from '@/domains-state'
import { useOfflineReason } from '@/offline'
import { useBundled } from '@/app-info-state'
import { formatCount } from '@eigenpost/i18n/format-number'
import { useT } from '@/i18n'
import { FRAME } from '@/frame'

export type Pending = { kind: 'turnOff' | 'delete'; domain: AdminDomain } | null

/** The brand a domain is given; a domain is given to one brand at a time. */
function brandOfDomain(brands: readonly AdminBrand[] | null, domain: string): AdminBrand | undefined {
  return (brands ?? []).find((brand) => brand.domains.includes(domain))
}

/** A domain's state word, with a turning mark while the server checks it. */
function DomainStatus({ domain }: { domain: AdminDomain }) {
  const t = useT()
  const status = domainStatus(domain, t)
  return (
    <span role={status.checking ? 'status' : undefined} className="inline-flex items-center gap-1.5">
      <StatusBadge tone={status.tone}>{status.text}</StatusBadge>
      {status.checking && status.text !== t('admin.domains.checking') && (
        <Spinner role="img" aria-label={t('admin.domains.checking')} className="size-3.5 text-muted-foreground" />
      )}
    </span>
  )
}

export function DomainsSection() {
  const [params] = useSearchParams()
  const [pending, setPending] = useState<Pending>(null)
  // An address from before a domain's pages lived under it.
  const asked = params.get('domain')
  if (asked) return <Navigate to={domainPath(asked.toLowerCase(), 'health')} replace />
  return (
    <>
      <DomainList onAct={setPending} />
      <DomainDialogs pending={pending} onClose={() => setPending(null)} />
    </>
  )
}

const COLUMNS = '@4xl:grid-cols-[minmax(0,2fr)_10rem_6rem_minmax(0,1.2fr)_7rem_minmax(0,1.5fr)_2.25rem]'
/** Without a mail server here a domain has no state, mailboxes or catch-all: its brand and web address. */
const SIGN_IN_COLUMNS = '@3xl:grid-cols-[minmax(0,2fr)_minmax(0,1.2fr)_minmax(0,2fr)_2.25rem]'

function DomainList({ onAct }: { onAct: (pending: Pending) => void }) {
  const t = useT()
  const navigate = useNavigate()
  const { data, error, reload } = useDomains()
  const bundled = useBundled()
  const hosted = bundled !== false
  const columns = hosted ? COLUMNS : SIGN_IN_COLUMNS
  const brands = useAdminLoad(listBrands)
  const [params] = useSearchParams()
  const [search, setSearch] = useState('')
  // The Overview's empty Domains panel links here with ?add to open the dialog at once.
  const [adding, setAdding] = useState(() => params.has('add'))
  const offlineReason = useOfflineReason()
  const noServer = isNoServer(error)
  const rows = (data ?? []).filter((item) => matches(search, item.domain, item.catchAll))
  const { page, pager } = usePaged(rows, search)

  return (
    <Page width="wide">
      <PageHeader title={t('admin.section.domains')} lead={t(hosted ? 'admin.domains.lead' : 'admin.domains.leadSignIn')} count={data?.length}>
        {!noServer && (
          <UnavailableIf reason={offlineReason}>
            <Button type="button" onClick={() => setAdding(true)}>
              <PlusIcon data-icon="inline-start" />
              {t('admin.domains.add')}
            </Button>
          </UnavailableIf>
        )}
      </PageHeader>

      {error !== null && <AdminLoadError error={error} fallback="admin.domains.loadFailed" onRetry={reload} />}
      {data === null && error === null && <AdminListSkeleton />}
      {data !== null && data.length === 0 && <EmptyLine>{t('admin.domains.none')}</EmptyLine>}

      {data !== null && data.length > 0 && (
        <div className="flex flex-col gap-3">
          <SearchField label={t('admin.domains.search')} value={search} onChange={setSearch} />
          {rows.length === 0 ? (
            <EmptyLine>{t('admin.noMatch')}</EmptyLine>
          ) : (
            <DataTable
              label={t('admin.section.domains')}
              columns={columns}
              heads={
                hosted
                  ? [
                      t('admin.domain'),
                      t('admin.domains.status'),
                      t('admin.section.mailboxes'),
                      t('admin.domains.brand'),
                      t('admin.domains.lastChecked'),
                      t('admin.domains.catchAll'),
                      <span key="actions" className="sr-only">{t('admin.actions')}</span>,
                    ]
                  : [t('admin.domain'), t('admin.domains.brand'), t('admin.page.webAddress'), <span key="actions" className="sr-only">{t('admin.actions')}</span>]
              }
            >
              {page.map((item) => {
                const brand = brandOfDomain(brands.data, item.domain)
                return (
                  <DataRow key={item.domain} columns={columns}>
                    <DataCell kind="main">
                      <Link
                        to={domainPath(item.domain)}
                        className={cn(
                          'inline-flex min-h-6 max-w-full items-center rounded-sm font-medium break-all underline-offset-4 outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring pointer-coarse:min-h-11',
                          item.disabled && 'text-muted-foreground',
                        )}
                      >
                        {item.domain}
                      </Link>
                    </DataCell>
                    {hosted && (
                    <DataCell label={t('admin.domains.status')}>
                      <Link to={domainPath(item.domain, 'health')} aria-label={t('admin.domains.checksOf', { domain: item.domain })} className="rounded-sm outline-none focus-visible:ring-2 focus-visible:ring-ring">
                        <DomainStatus domain={item} />
                      </Link>
                    </DataCell>
                    )}
                    {hosted && (
                    <DataCell label={t('admin.section.mailboxes')}>
                      <span className="tabular-nums">{formatCount(item.mailboxes)}</span>
                    </DataCell>
                    )}
                    <DataCell label={t('admin.domains.brand')}>
                      {brand === undefined ? (
                        <span className="text-muted-foreground">{brands.data === null ? '' : t('admin.domains.brandDefault')}</span>
                      ) : (
                        <Link to={`/brands/${encodeURIComponent(brand.id)}`} className="block truncate rounded-sm underline-offset-4 outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring" title={brand.name}>
                          {brand.name}
                        </Link>
                      )}
                    </DataCell>
                    {hosted ? (
                    <>
                    <DataCell label={t('admin.domains.lastChecked')}>
                      {item.checkedAt === null ? <span className="text-muted-foreground">–</span> : <Age at={item.checkedAt} className="text-xs" />}
                    </DataCell>
                    <DataCell label={t('admin.domains.catchAll')}>
                      <span className={cn('block truncate', item.catchAll === null && 'text-muted-foreground')} title={item.catchAll ?? undefined}>
                        {item.catchAll ?? t('admin.domains.catchAllNone')}
                      </span>
                    </DataCell>
                    </>
                    ) : (
                    <DataCell label={t('admin.page.webAddress')}>
                      <span dir="ltr" className={cn('block truncate', !item.webmail && 'text-muted-foreground')} title={item.webmail ?? undefined}>
                        {item.webmail || t('admin.source.none')}
                      </span>
                    </DataCell>
                    )}
                    <DataCell kind="actions">
                      <DomainMenu domain={item} onAct={onAct} />
                    </DataCell>
                  </DataRow>
                )
              })}
            </DataTable>
          )}
          <Pager state={pager} />
        </div>
      )}

      <AddDomainDialog
        open={adding}
        onClose={() => setAdding(false)}
        onAdded={(added) => {
          reload()
          // Without a mail server here there are no checks to wait for.
          void navigate(domainPath(added.domain, hosted ? 'health' : ''), { state: { routedElsewhere: added.routedElsewhere === true } })
        }}
      />
    </Page>
  )
}

/** A domain's actions: open it, turn it off or on, delete it (not while it has mailboxes). */
function DomainMenu({ domain, onAct }: { domain: AdminDomain; onAct: (pending: Pending) => void }) {
  const t = useT()
  const notify = useNotify()
  const { reload } = useDomains()
  const bundled = useBundled()

  async function turnOn() {
    const startedAt = Date.now()
    try {
      await setDomainDisabled(domain.domain, false)
      reload()
    } catch (err) {
      notify({ tone: 'danger', text: adminErrorText(err, 'admin.domains.updateFailed'), startedAt })
    }
  }

  return (
    <RowMenu label={t('admin.actionsFor', { name: domain.domain })}>
      <DropdownMenuItem render={<Link to={domainPath(domain.domain)} />}>{t('admin.open')}</DropdownMenuItem>
      <SuspendItem domain={domain} bundled={bundled} onTurnOn={() => void turnOn()} onSuspend={() => onAct({ kind: 'turnOff', domain })} />
      <DropdownMenuSeparator />
      {domain.mailboxes > 0 ? (
        <UnavailableItem reason={t('admin.domains.hasMailboxes', { count: domain.mailboxes })}>{t('admin.deleteEllipsis')}</UnavailableItem>
      ) : (
        <DropdownMenuItem variant="destructive" onClick={() => onAct({ kind: 'delete', domain })}>
          {t('admin.deleteEllipsis')}
        </DropdownMenuItem>
      )}
    </RowMenu>
  )
}

/** Suspend, or Turn on for a suspended domain; a domain without a mail server here has nothing to suspend. */
export function SuspendItem({ domain, bundled, onTurnOn, onSuspend }: { domain: AdminDomain; bundled: boolean | undefined; onTurnOn: () => void; onSuspend: () => void }) {
  const t = useT()
  if (bundled !== true) return <UnavailableItem reason={t('admin.bundledOnly')}>{t('admin.turnOffEllipsis')}</UnavailableItem>
  if (domain.disabled) return <DropdownMenuItem onClick={onTurnOn}>{t('admin.turnOn')}</DropdownMenuItem>
  return (
    <DropdownMenuItem variant="destructive" onClick={onSuspend}>
      {t('admin.turnOffEllipsis')}
    </DropdownMenuItem>
  )
}

export function DomainDialogs({ pending, onClose, onDeleted }: { pending: Pending; onClose: () => void; onDeleted?: () => void }) {
  const t = useT()
  const { reload } = useDomains()
  const bundled = useBundled()
  const name = pending?.domain.domain ?? ''
  return (
    <>
      <TypeToConfirmDialog
        open={pending?.kind === 'turnOff'}
        title={t('admin.domains.turnOffTitle', { domain: name })}
        body={t('admin.domains.turnOffWarning')}
        expected={name}
        typeLabel={t('admin.domains.typeDomain')}
        confirm={t('admin.turnOff')}
        failed="admin.domains.updateFailed"
        onConfirm={async (typed) => {
          await setDomainDisabled(name, true, typed.toLowerCase())
          reload()
        }}
        onClose={onClose}
      />
      <TypeToConfirmDialog
        open={pending?.kind === 'delete'}
        title={t('admin.deleteConfirm', { name })}
        body={t(bundled === false ? 'admin.domains.deleteWarningSignIn' : 'admin.domains.deleteWarning')}
        expected={name}
        typeLabel={t('admin.domains.typeDomain')}
        confirm={t('admin.domains.delete')}
        failed="admin.domains.removeFailed"
        onConfirm={async () => {
          await removeDomain(name)
          reload()
          onDeleted?.()
        }}
        onClose={onClose}
      />
    </>
  )
}

function AddDomainDialog({ open, onClose, onAdded }: { open: boolean; onClose: () => void; onAdded: (added: AddedDomain) => void }) {
  const t = useT()
  const id = useId()
  const [domain, setDomain] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const name = domain.trim().toLowerCase()
    if (!name) return
    setBusy(true)
    setError(null)
    try {
      const added = await addDomain(name)
      setDomain('')
      onClose()
      onAdded(added)
    } catch (err) {
      setError(mailChangeErrorText(err, 'admin.domains.addFailed'))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next && !busy) {
          setError(null)
          onClose()
        }
      }}
    >
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t('admin.domains.newTitle')}</DialogTitle>
        </DialogHeader>
        <form id={`${id}-form`} className="flex flex-col gap-1.5" onSubmit={(event) => void handleSubmit(event)}>
          <Label htmlFor={`${id}-domain`}>{t('admin.domain')}</Label>
          <Input
            id={`${id}-domain`}
            required
            autoFocus
            autoComplete="off"
            spellCheck={false}
            inputMode="url"
            placeholder="example.org"
            value={domain}
            disabled={busy}
            aria-invalid={error !== null}
            aria-describedby={error !== null ? `${id}-error` : undefined}
            onChange={(event) => setDomain(event.target.value)}
          />
          {error !== null && (
            <p id={`${id}-error`} role="alert" className="text-sm text-destructive">
              {error}
            </p>
          )}
        </form>
        <DialogFooter>
          <CancelButton disabled={busy} />
          <Button type="submit" form={`${id}-form`} disabled={busy}>
            {t('admin.domains.add')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

/** The open page of a domain (its sidebar picks between them); a domain the server doesn't have says so. */
export function DomainLayout() {
  const t = useT()
  const name = useRouteDomain() ?? ''
  const { data, error, reload } = useDomains()
  const known = data?.some((item) => item.domain === name)

  return (
    <div className="flex flex-col gap-6">
      {error !== null && <AdminLoadError error={error} fallback="admin.domains.loadFailed" onRetry={reload} />}
      {known === false ? (
        <EmptyLine>
          {t('admin.domains.unknown', { domain: name })}{' '}
          <Link to="/domains" className="underline underline-offset-4">
            {t('admin.section.domains')}
          </Link>
        </EmptyLine>
      ) : (
        <Outlet />
      )}
    </div>
  )
}

/** A domain's Health checks page: the stored result at once with its age, and the way to its records. */
export function DomainHealthSection() {
  const t = useT()
  const name = useRouteDomain() ?? ''
  const location = useLocation()
  const { data, reload: reloadDomains } = useDomains()
  const domain = data?.find((item) => item.domain === name)
  const { state, recheck } = useDomainCheck(name)
  const routedElsewhere = (location.state as { routedElsewhere?: boolean } | null)?.routedElsewhere === true
  const status = domain === undefined ? null : domainStatus(domain, t, state.data)
  const checkedAt = state.data?.checkedAt ?? domain?.checkedAt ?? null

  // The domain list's state follows a finished check.
  const checking = state.checking
  useEffect(() => {
    if (!checking) reloadDomains()
  }, [checking, reloadDomains])

  return (
    <Page width="wide">
      <PageHeader title={t('admin.page.healthChecks')} lead={t('admin.checks.lead')}>
        {status !== null && <StatusBadge tone={status.tone}>{status.text}</StatusBadge>}
        {checkedAt !== null && (
          <span className="text-xs text-muted-foreground">
            {t('admin.domains.checkedAge')} <Age at={checkedAt} />
          </span>
        )}
        <Button type="button" variant="outline" size="sm" disabled={state.checking} onClick={recheck}>
          <RefreshCwIcon data-icon="inline-start" className={cn(state.checking && 'motion-safe:animate-spin')} />
          {state.checking ? t('admin.domains.checking') : t('admin.records.checkAgain')}
        </Button>
      </PageHeader>

      {routedElsewhere && <RoutedElsewhere domain={name} />}
      <DomainHealth state={state} />
      <Link to={domainPath(name, 'dns')} className="inline-flex w-fit items-center gap-1.5 rounded-sm text-sm font-medium underline-offset-4 outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring">
        {t('admin.records.title')}
        <ArrowRightIcon aria-hidden className="size-4 rtl:-scale-x-100" />
      </Link>
    </Page>
  )
}

/** The settings a mail app needs for a domain's mailboxes. */
export function MailAppsSection() {
  const t = useT()
  return (
    <Page width="wide">
      <PageHeader title={t('admin.domains.clientSettings')} lead={t('admin.page.mailAppsLead')} />
      <ClientSettings domain={useRouteDomain() ?? ''} />
    </Page>
  )
}

/** The domain's mail still goes to another server: the operator removes its entry and restarts. */
function RoutedElsewhere({ domain }: { domain: string }) {
  const t = useT()
  // For the install's folder. All three services read the operator file at start.
  const command = `docker compose run --rm config server-remove ${domain} && docker compose restart auth webmail admin`
  return (
    <Notice tone="warning">
      <div className="flex flex-col gap-2">
        <p className="font-medium">{t('admin.domains.routedElsewhere')}</p>
        <p>{t('admin.domains.routedElsewhereRun')}</p>
        <div className="flex max-w-xl items-center gap-1 rounded-md border border-current/20 bg-background/60 ps-3">
          <code dir="ltr" className="min-w-0 flex-1 font-mono text-sm break-all text-foreground">
            {command}
          </code>
          <CopyButton text={command} label={t('admin.domains.copyCommand')} />
        </div>
      </div>
    </Notice>
  )
}

function ClientSettings({ domain }: { domain: string }) {
  const t = useT()
  const load = useCallback(() => getClientSettings(domain), [domain])
  const { data, error, reload } = useAdminLoad(load)
  return (
    <section className="flex flex-col gap-3" aria-label={t('admin.domains.clientSettings')}>
      {error !== null && <AdminLoadError error={error} fallback="admin.domains.clientSettingsFailed" onRetry={reload} />}
      {data === null && error === null && <Skeleton className="h-24 w-full max-w-3xl" />}
      {data !== null && (
        <div className="grid max-w-3xl gap-3 @2xl:grid-cols-2">
          <Endpoint title={t('admin.domains.incoming')} endpoint={data.imap} />
          <Endpoint title={t('admin.domains.outgoing')} endpoint={data.smtp} />
        </div>
      )}
    </section>
  )
}

function Endpoint({ title, endpoint }: { title: string; endpoint: ClientEndpoint }) {
  const t = useT()
  const security = endpoint.security === 'starttls' ? t('admin.domains.starttls') : t('admin.domains.tls')
  const fields = [
    { label: t('admin.domains.host'), value: endpoint.host },
    { label: t('admin.domains.port'), value: String(endpoint.port) },
    { label: t('admin.domains.security'), value: security },
  ]
  return (
    <div className={`${FRAME} flex flex-col gap-1 p-3`}>
      <h3 className="text-sm font-semibold">{title}</h3>
      <dl className="flex flex-col">
        {fields.map((field) => (
          <div key={field.label} className="flex items-center gap-2">
            <dt className="w-16 shrink-0 text-xs text-muted-foreground">{field.label}</dt>
            <dd className="flex min-w-0 flex-1 items-center gap-1">
              <code dir="ltr" className="min-w-0 flex-1 font-mono text-sm break-all">
                {field.value}
              </code>
              <CopyButton text={field.value} label={t('admin.domains.copyField', { field: `${title} ${field.label}` })} />
            </dd>
          </div>
        ))}
      </dl>
    </div>
  )
}
