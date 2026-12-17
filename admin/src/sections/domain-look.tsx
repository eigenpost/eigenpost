/**
 * A domain's Look pages: its Brand, picked from the brands (or none, the default design), the same assignment a
 * brand's Used by page makes; its own Web address, beside the server's; and its Mail server, its own or the
 * server default. Each says what it takes from the server while it sets nothing of its own.
 */
import { useState } from 'react'
import { Link } from 'react-router'
import { getSettings, listBrands, putSetting, setBrandAssignments } from '@eigenpost/api'
import type { AdminBrand, MailServer, MailServersSetting } from '@eigenpost/api/types'
import { Button } from '@eigenpost/ui/components/button'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { Notice } from '@eigenpost/ui/components/notice'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { useNotify } from '@eigenpost/ui/lib/notify'
import { AdminLoadError, ConfirmDialog, Page, PageHeader } from '@/sections/admin-shared'
import { AnswerGroup, LeaveGuard } from '@/sections/access-rows'
import { SaveBar, SaveButton } from '@/sections/settings-card'
import { ServerDefault } from '@/sections/page-parts'
import { ServerDialog, ServerLines } from '@/sections/settings-mail-servers'
import { brandPath } from '@/brand-pages'
import { useDomains, useRouteDomain } from '@/domains-state'
import { useBundled } from '@/app-info-state'
import { adminErrorText, useAdminLoad } from '@/use-admin'
import { useT } from '@/i18n'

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

/** The domain's own webmail address, beside the server's. Stored in the operator file today, so not yet saved here. */
export function DomainWebAddressSection() {
  const t = useT()
  const name = useRouteDomain() ?? ''
  const settings = useAdminLoad(getSettings)
  const domain = useDomains().data?.find((item) => item.domain === name)
  const own = domain?.signInAt ?? ''
  const serverUrl = settings.data?.webmail.value.url ?? ''

  return (
    <Page width="form">
      <PageHeader title={t('admin.page.webAddress')} lead={t('admin.page.domainWebAddressLead')} />
      {settings.error !== null && <AdminLoadError error={settings.error} fallback="admin.settings.loadFailed" onRetry={settings.reload} />}
      {(settings.data === null || domain === undefined) && settings.error === null && <Loading />}
      {settings.data !== null && domain !== undefined && (
        <div className="flex flex-col gap-6">
          <ServerDefault to="/web-address">{serverUrl || t('admin.source.none')}</ServerDefault>
          <AnswerGroup<string>
            question={t('admin.page.webAddressQuestion', { domain: name })}
            value={own === '' ? DEFAULT : OWN}
            disabled
            options={[
              { value: DEFAULT, label: t('admin.inherit.useDefault') },
              { value: OWN, label: t('admin.inherit.setFor', { domain: name }) },
            ]}
            onChoose={() => undefined}
          />
          <div className="flex max-w-md flex-col gap-1.5">
            <Label htmlFor="domain-web-address">{t('admin.settings.webmail.url')}</Label>
            <Input id="domain-web-address" dir="ltr" disabled value={own} placeholder={`https://mail.${name}`} />
          </div>
          <SaveBar>
            <SaveButton busy={false} dirty reason={t('admin.page.coming')} />
          </SaveBar>
        </div>
      )}
    </Page>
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
