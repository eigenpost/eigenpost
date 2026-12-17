/**
 * A domain's Settings pages: its Brand, picked from the brands (or none, the default design), the same assignment a
 * brand's Used by page makes; its Web address, its own or the default, with what it needs to answer; and its Mail
 * server, its own or the server default. Each says what it takes from the server while it sets nothing of its own.
 */
import { useId, useState } from 'react'
import { Link } from 'react-router'
import { ApiError, getSettings, listBrands, putSetting, setBrandAssignments } from '@eigenpost/api'
import type { AccessSetting, AdminBrand, AdminDomain, MailServer, MailServersSetting, Setting } from '@eigenpost/api/types'
import { Button } from '@eigenpost/ui/components/button'
import { Checkbox } from '@eigenpost/ui/components/checkbox'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { Notice } from '@eigenpost/ui/components/notice'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { useNotify } from '@eigenpost/ui/lib/notify'
import { AdminLoadError, ConfirmDialog, Page, PageHeader, StatusBadge } from '@/sections/admin-shared'
import { AnswerGroup, LeaveGuard } from '@/sections/access-rows'
import { SaveBar, SaveButton } from '@/sections/settings-card'
import { useSettingSave } from '@/sections/settings-save'
import { WEBMAIL_SOURCE, domainEntry, webmailAddress, withDomainEntry } from '@/access-domain'
import { AdminHostReach, AdminHostRecords } from '@/admin-hosts'
import { hostOf } from '@/admin-host-rules'
import { ServerDefault } from '@/sections/page-parts'
import { ServerDialog, ServerLines } from '@/sections/settings-mail-servers'
import { brandPath } from '@/brand-pages'
import { useDomains, useRouteDomain } from '@/domains-state'
import { useAppInfo, useBundled } from '@/app-info-state'
import { adminErrorText, useAdminLoad } from '@/use-admin'
import { t, useT } from '@/i18n'

const DEFAULT = 'default'
const OWN = 'own'

function Loading() {
  const t = useT()
  return (
    <div role="status">
      <span className="sr-only">{t('admin.loading')}</span>
      <Skeleton className="h-48 w-full rounded-xl" />
    </div>
  )
}

/** The brand the domain shows: one of the brands, or none for the default design. Saved as the brand's own assignment. */
export function DomainBrandSection() {
  const t = useT()
  const notify = useNotify()
  const name = useRouteDomain() ?? ''
  const brands = useAdminLoad(listBrands)
  const current = brands.data?.find((brand) => brand.domains.includes(name)) ?? null
  const [chosen, setChosen] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const value = chosen ?? current?.id ?? DEFAULT
  const dirty = value !== (current?.id ?? DEFAULT)

  async function save() {
    const startedAt = Date.now()
    setBusy(true)
    setError(null)
    try {
      const assign = (brand: AdminBrand, domains: string[]) => setBrandAssignments(brand.id, { hosts: brand.hosts, domains, users: brand.users })
      const next = brands.data?.find((brand) => brand.id === value)
      // Given to a brand, the domain leaves any other; back to the default, it leaves its brand.
      if (next !== undefined) await assign(next, [...next.domains, name])
      else if (current !== null) await assign(current, current.domains.filter((domain) => domain !== name))
      notify({ tone: 'success', text: t('admin.settings.saved', { setting: t('admin.page.brand') }), startedAt })
      setChosen(null)
      brands.reload()
    } catch (err) {
      setError(adminErrorText(err, 'admin.settings.saveFailed'))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Page width="form">
      <PageHeader title={t('admin.page.brand')} lead={t('admin.page.domainBrandLead')} />
      {brands.error !== null && <AdminLoadError error={brands.error} fallback="admin.brand.loadFailed" onRetry={brands.reload} />}
      {brands.data === null && brands.error === null && <Loading />}
      {brands.data !== null && (
        <form
          noValidate
          className="flex flex-col gap-6"
          onSubmit={(event) => {
            event.preventDefault()
            if (dirty) void save()
          }}
        >
          <LeaveGuard dirty={dirty && !busy} />
          <AnswerGroup<string>
            question={t('admin.page.brandQuestion', { domain: name })}
            value={value}
            disabled={busy}
            options={[
              { value: DEFAULT, label: t('admin.domains.brandDefault') },
              ...brands.data.map((brand) => ({
                value: brand.id,
                label: brand.name,
                detail: brand.domains.filter((domain) => domain !== name).length > 0 ? t('admin.page.alsoOn', { domains: brand.domains.filter((domain) => domain !== name).join(', ') }) : undefined,
              })),
            ]}
            onChoose={setChosen}
          />
          {value !== DEFAULT && (
            <Button variant="link" className="w-fit px-0" render={<Link to={brandPath(value)} />} nativeButton={false}>
              {t('admin.page.editBrand')}
            </Button>
          )}
          {error !== null && <Notice tone="danger">{error}</Notice>}
          <SaveBar>
            <SaveButton busy={busy} dirty={dirty} />
          </SaveBar>
        </form>
      )}
    </Page>
  )
}

/**
 * The domain's own webmail address, or the default, and whether its users sign in only there; then what the
 * address needs to answer: its DNS records and whether it reaches this server yet. Saved in the `access` setting.
 */
export function DomainWebAddressSection() {
  const t = useT()
  const name = useRouteDomain() ?? ''
  const settings = useAdminLoad(getSettings)
  const domains = useDomains()
  // A save answers the setting as it now stands.
  const [saved, setSaved] = useState<Setting<AccessSetting> | null>(null)
  const access = saved ?? settings.data?.access ?? null
  const domain = domains.data?.find((item) => item.domain === name)

  return (
    <Page width="form">
      <PageHeader title={t('admin.page.webAddress')} lead={t('admin.page.domainWebAddressLead')} />
      {settings.error !== null && <AdminLoadError error={settings.error} fallback="admin.settings.loadFailed" onRetry={settings.reload} />}
      {(access === null || domain === undefined) && settings.error === null && <Loading />}
      {settings.data !== null && access !== null && domain !== undefined && (
        <WebAddressForm
          // Keyed by what is stored, so a save starts the form afresh from the answer.
          key={`${name}-${JSON.stringify(domainEntry(access.value, name))}`}
          domain={domain}
          access={access}
          serverUrl={settings.data.webmail.value.url ?? ''}
          onSaved={(next) => {
            setSaved(next)
            domains.reload()
          }}
        />
      )}
    </Page>
  )
}

/** A refused save of a domain's web address in plain words; the server's own message is never shown. */
function webAddressErrorText(err: unknown, host: string | null): string {
  // The shared error type doesn't list the codes only this route answers.
  const code: string | undefined = err instanceof ApiError ? err.code : undefined
  switch (code) {
    case 'invalid_request':
      return err instanceof ApiError && err.field?.endsWith('.webmail') === true ? t('admin.domainAccess.addressInvalid') : adminErrorText(err, 'admin.settings.saveFailed')
    case 'host_in_use':
      return t('admin.setup.hosts.inUse', { host: hostOf(host) ?? '' })
    case 'webmail_site_missing':
      return t('admin.setup.hosts.webmailSiteMissing')
    case 'web_server_refused':
      return t('admin.setup.hosts.refused')
    default:
      return adminErrorText(err, 'admin.settings.saveFailed')
  }
}

function WebAddressForm({
  domain,
  access,
  serverUrl,
  onSaved,
}: {
  domain: AdminDomain
  access: Setting<AccessSetting>
  serverUrl: string
  onSaved: (setting: Setting<AccessSetting>) => void
}) {
  const t = useT()
  const id = useId()
  const bundled = useBundled()
  const info = useAppInfo()
  const entry = domainEntry(access.value, domain.domain)
  const stored = entry.webmail ?? null
  const [mode, setMode] = useState(stored === null ? DEFAULT : OWN)
  // Starts from the address in force, so setting one's own begins from what works now.
  const [url, setUrl] = useState(stored ?? domain.webmail ?? '')
  const [only, setOnly] = useState(entry.signInOnlyThere === true)
  const [invalid, setInvalid] = useState(false)
  const { save, busy, error, field } = useSettingSave('access', t('admin.page.webAddress'), onSaved, (err) => webAddressErrorText(err, typed))
  const typed = webmailAddress(url)
  const own = mode === OWN ? (typed ?? url.trim()) : null
  const dirty = own !== stored || only !== (entry.signInOnlyThere === true)
  // The address as it would answer: the one typed, else the one in force.
  const host = hostOf(own === null ? domain.webmail : typed)
  // A refusal about the address itself marks its field.
  const refused = error !== null && field !== null && field.endsWith('.webmail')

  function submit() {
    if (!dirty) return
    if (mode === OWN && typed === null) {
      setInvalid(true)
      document.getElementById(`${id}-url`)?.focus()
      return
    }
    void save(withDomainEntry(access.value, { ...entry, webmail: mode === OWN ? typed : null, signInOnlyThere: only }, bundled === true))
  }

  return (
    <form
      noValidate
      className="flex flex-col gap-8"
      onSubmit={(event) => {
        event.preventDefault()
        submit()
      }}
    >
      <LeaveGuard dirty={dirty && !busy} />
      {/* Only the operator's starting value needs saying: the choice below shows the other two. */}
      {domain.webmailSource === 'file' && (
        <p className="flex flex-wrap items-center gap-x-2 gap-y-1 text-sm">
          <span className="text-muted-foreground">{t('admin.webAddress.inForce')}</span>
          <span dir="ltr" className="font-medium break-all">
            {domain.webmail || t('admin.source.none')}
          </span>
          <StatusBadge tone="neutral">{t(WEBMAIL_SOURCE[domain.webmailSource])}</StatusBadge>
        </p>
      )}
      <div className="flex flex-col gap-3">
        <ServerDefault to="/web-address">{serverUrl || t('admin.source.none')}</ServerDefault>
        <AnswerGroup<string>
          question={t('admin.page.webAddressQuestion', { domain: domain.domain })}
          value={mode}
          disabled={busy}
          options={[
            { value: DEFAULT, label: t('admin.inherit.useDefault') },
            {
              value: OWN,
              label: t('admin.inherit.setFor', { domain: domain.domain }),
              content: (
                <div className="flex max-w-md flex-col gap-1.5 ps-7">
                  <Label htmlFor={`${id}-url`}>{t('admin.settings.webmail.url')}</Label>
                  <Input
                    id={`${id}-url`}
                    type="url"
                    dir="ltr"
                    autoComplete="off"
                    spellCheck={false}
                    placeholder={`https://mail.${domain.domain}`}
                    value={url}
                    disabled={busy}
                    aria-invalid={invalid || refused}
                    aria-describedby={invalid ? `${id}-url-error` : undefined}
                    onChange={(event) => {
                      setUrl(event.target.value)
                      setInvalid(false)
                    }}
                  />
                  {invalid && (
                    <p id={`${id}-url-error`} role="alert" className="text-sm text-destructive">
                      {t('admin.domainAccess.addressInvalid')}
                    </p>
                  )}
                </div>
              ),
            },
          ]}
          onChoose={(next) => {
            setMode(next)
            setInvalid(false)
          }}
        />
      </div>
      <div className="flex items-center gap-3">
        <Checkbox id={`${id}-only`} checked={only} disabled={busy || (host === null && !only)} onCheckedChange={(checked: boolean) => setOnly(checked)} />
        <Label htmlFor={`${id}-only`}>{t('admin.webAddress.signInOnlyThere')}</Label>
      </div>
      {host !== null && (
        <>
          <AdminHostRecords hosts={[host]} addresses={info?.publicAddresses} heading="h2" />
          <AdminHostReach hosts={[host]} heading="h2" />
        </>
      )}
      {bundled === false && <p className="text-sm text-muted-foreground">{t('admin.webAddress.ownProxy')}</p>}
      {error !== null && <Notice tone="danger">{error}</Notice>}
      <SaveBar>
        <SaveButton busy={busy} dirty={dirty} />
      </SaveBar>
    </form>
  )
}

/** The domain's own IMAP, SMTP and Sieve servers, or the server default. Saved at once, from its dialog. */
export function DomainMailServerSection() {
  const t = useT()
  const notify = useNotify()
  const name = useRouteDomain() ?? ''
  const bundled = useBundled()
  const settings = useAdminLoad(getSettings)
  const [editing, setEditing] = useState(false)
  const [opened, setOpened] = useState(0)
  const [removing, setRemoving] = useState(false)
  const stored = settings.data?.mailServers.value
  const value: MailServersSetting = { default: stored?.default ?? null, domains: stored?.domains ?? [] }
  const own: MailServer | null = value.domains.find((entry) => entry.domain === name)?.server ?? null

  async function store(next: MailServersSetting) {
    const startedAt = Date.now()
    await putSetting('mailServers', next)
    notify({ tone: 'success', text: t('admin.settings.saved', { setting: t('admin.page.mailServer') }), startedAt })
    settings.reload()
  }

  function edit() {
    setEditing(true)
    setOpened((count) => count + 1)
  }

  return (
    <Page width="form">
      <PageHeader title={t('admin.page.mailServer')} lead={t('admin.page.domainMailServerLead')} />
      {settings.error !== null && <AdminLoadError error={settings.error} fallback="admin.settings.loadFailed" onRetry={settings.reload} />}
      {settings.data === null && settings.error === null && <Loading />}
      {settings.data !== null && (
        <div className="flex flex-col gap-6">
          <ServerDefault to="/mail-servers">
            {value.default !== null ? (
              <span className="inline-flex flex-col">
                <ServerLines server={value.default} />
              </span>
            ) : bundled === true ? (
              t('admin.page.thisServer')
            ) : (
              t('admin.source.none')
            )}
          </ServerDefault>
          <AnswerGroup<string>
            question={t('admin.page.mailServerQuestion', { domain: name })}
            value={own === null ? DEFAULT : OWN}
            options={[
              { value: DEFAULT, label: t('admin.inherit.useDefault') },
              {
                value: OWN,
                label: t('admin.inherit.setFor', { domain: name }),
                content:
                  own === null ? undefined : (
                    <div className="flex flex-col gap-2 ps-7 text-sm text-muted-foreground">
                      <ServerLines server={own} />
                      <Button type="button" variant="outline" size="sm" className="w-fit" onClick={edit}>
                        {t('admin.settings.mailServers.edit')}
                      </Button>
                    </div>
                  ),
              },
            ]}
            onChoose={(answer) => (answer === OWN ? edit() : own !== null && setRemoving(true))}
          />
        </div>
      )}
      <ServerDialog
        key={opened}
        open={editing}
        editing={{ kind: 'domain', domain: name }}
        server={own}
        takenDomains={value.domains.map((entry) => entry.domain).filter((domain) => domain !== name)}
        onClose={() => setEditing(false)}
        onSave={async (_domain, server) => {
          await store({ ...value, domains: [...value.domains.filter((entry) => entry.domain !== name), { domain: name, server }] })
        }}
      />
      <ConfirmDialog
        open={removing}
        title={t('admin.settings.mailServers.removeDomainTitle', { domain: name })}
        confirm={t('admin.inherit.useDefault')}
        failed="admin.settings.saveFailed"
        onConfirm={() => store({ ...value, domains: value.domains.filter((entry) => entry.domain !== name) })}
        onClose={() => setRemoving(false)}
      />
    </Page>
  )
}
