/**
 * The admin app's one-setting pages (Assistants, Web address, Mail servers, Admin addresses, Updates). Each
 * card's fields start from the value in force, and a save applies at once. A default that domains replace
 * names them. Enter saves a card only once something changed.
 */
import { useEffect, useId, useState, type FormEvent, type ReactNode } from 'react'
import { useLocation } from 'react-router'
import { getSettings } from '@eigenpost/api'
import type { AssistantsSetting, OperatorSettingKey, OperatorSettings, Setting, VersionCheckSetting } from '@eigenpost/api/types'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { Switch } from '@eigenpost/ui/components/switch'
import { AdminLoadError, Page, PageHeader } from '@/sections/admin-shared'
import { EigenpostVersion } from '@/sections/eigenpost-version'
import { MailServersCard } from '@/sections/settings-mail-servers'
import { SaveButton, SettingCard } from '@/sections/settings-card'
import { same, useSettingSave } from '@/sections/settings-save'
import { AnswerGroup, LeaveGuard } from '@/sections/access-rows'
import { AdminHostReach, AdminHostRecords, AdminHostsField, LeaveOutDialog } from '@/admin-hosts'
import { hostOf, hostsErrorText, leftOutHost, type HostRules } from '@/admin-host-rules'
import { useAppInfo } from '@/app-info-state'
import { useAdminLoad } from '@/use-admin'
import { useDomains } from '@/domains-state'
import { SetDifferentlyOn } from '@/sections/page-parts'
import { useT, type TranslationKey } from '@/i18n'

type SettingsGroup = 'assistants' | 'webAddress' | 'mailServers' | 'adminAddresses' | 'updates'

const TITLES: Record<SettingsGroup, TranslationKey> = {
  assistants: 'admin.settings.assistants.title',
  webAddress: 'admin.page.webAddress',
  mailServers: 'admin.settings.mailServers.title',
  adminAddresses: 'admin.page.adminAddresses',
  updates: 'admin.settings.versionCheck.title',
}

const LEADS = {
  assistants: 'admin.settings.assistants.lead',
  webAddress: 'admin.settings.webmail.description',
  mailServers: 'admin.page.mailServersLead',
  adminAddresses: 'admin.settings.adminHosts.description',
  updates: 'admin.page.updatesLead',
} as const satisfies Record<SettingsGroup, TranslationKey>

export const AssistantsSettingsSection = () => <SettingsPage group="assistants" />
export const WebAddressSection = () => <SettingsPage group="webAddress" />
export const MailServersSection = () => <SettingsPage group="mailServers" />
export const AdminAddressesSection = () => <SettingsPage group="adminAddresses" />
export const UpdatesSection = () => <SettingsPage group="updates" />

function SettingsPage({ group }: { group: SettingsGroup }) {
  const t = useT()
  const { data, error, reload } = useAdminLoad(getSettings)
  const domains = useDomains()
  // Each card's saves land here, so one card saving never resets what another has unsaved.
  const [saved, setSaved] = useState<Partial<OperatorSettings>>({})
  const settings = data === null ? null : { ...data, ...saved }
  const loaded = data !== null
  const { hash } = useLocation()

  // A link to one card (`#webmail`) opens the page with that card's field ready to type in.
  useEffect(() => {
    if (!loaded || hash === '') return
    document.getElementById(hash.slice(1))?.querySelector<HTMLElement>('input')?.focus()
  }, [loaded, hash])

  function update<K extends OperatorSettingKey>(key: K, setting: NonNullable<OperatorSettings[K]>) {
    setSaved((previous) => ({ ...previous, [key]: setting }))
  }

  // The domains that replace this page's default with their own.
  let overridden: { domains: string[]; page: string } | null = null
  let cards: ReactNode = null
  if (settings !== null && group === 'assistants') {
    cards = (
      <AssistantsCard
        key={`assistants-${JSON.stringify(settings.assistants)}`}
        setting={settings.assistants}
        onSaved={(next) => update('assistants', next)}
      />
    )
  } else if (settings !== null && group === 'webAddress') {
    overridden = { domains: (domains.data ?? []).filter((item) => item.webmailSource !== 'server').map((item) => item.domain), page: 'web-address' }
    cards = <WebmailCard key={`webmail-${JSON.stringify(settings.webmail)}`} setting={settings.webmail} onSaved={(next) => update('webmail', next)} />
  } else if (settings !== null && group === 'mailServers') {
    overridden = { domains: (settings.mailServers.value.domains ?? []).map((entry) => entry.domain), page: 'mail-server' }
    cards = <MailServersCard setting={settings.mailServers} onSaved={(next) => update('mailServers', next)} />
  } else if (settings !== null && group === 'adminAddresses') {
    cards = (
      <AdminHostsCard
        key={`adminHosts-${JSON.stringify(settings.adminHosts)}`}
        setting={settings.adminHosts}
        webmailUrl={settings.webmail.value.url}
        onSaved={(next) => update('adminHosts', next)}
      />
    )
  } else if (settings !== null) {
    cards = (
      <>
        <EigenpostVersion checks={settings.versionCheck.value.enabled} />
        <VersionCheckCard
          key={`versionCheck-${JSON.stringify(settings.versionCheck)}`}
          setting={settings.versionCheck}
          onSaved={(next) => update('versionCheck', next)}
        />
      </>
    )
  }

  return (
    <Page width="form">
      <PageHeader title={t(TITLES[group])} lead={t(LEADS[group])} />
      {overridden !== null && <SetDifferentlyOn domains={overridden.domains} page={overridden.page} />}

      {error !== null && <AdminLoadError error={error} fallback="admin.settings.loadFailed" onRetry={reload} />}

      {settings === null && error === null && (
        <div className="flex flex-col gap-4" role="status">
          <span className="sr-only">{t('admin.loading')}</span>
          <Skeleton className="h-40 w-full rounded-xl" />
        </div>
      )}

      {cards !== null && <div className="flex flex-col gap-10">{cards}</div>}
    </Page>
  )
}

type AssistantsAnswer = 'anyone' | 'off'

/**
 * Whether assistants can connect: on for anyone who can sign in, or off. Turning them off refuses connected
 * assistants but keeps them. Who can't sign in at all is the Blocklist page's.
 */
function AssistantsCard({
  setting,
  onSaved,
}: {
  setting: Setting<AssistantsSetting>
  onSaved: (setting: Setting<AssistantsSetting>) => void
}) {
  const t = useT()
  const id = useId()
  const [value, setValue] = useState<AssistantsSetting>(setting.value)
  const title = t('admin.settings.assistants.title')
  const { save, busy, error, field } = useSettingSave('assistants', title, onSaved)
  const dirty = !same(value, setting.value)
  // Turning off refuses the assistants already connected; their connections stay.
  const turningOff = setting.value.enabled && !value.enabled
  const answer: AssistantsAnswer = value.enabled ? 'anyone' : 'off'

  return (
    <form
      noValidate
      onSubmit={(event) => {
        event.preventDefault()
        if (dirty) void save(value)
      }}
    >
      <LeaveGuard dirty={dirty && !busy} />
      <SettingCard
        id={id}
        title={title}
        error={error}
        errorField={field}
        bare
        footer={
          <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
            <SaveButton busy={busy} dirty={dirty} />
            {turningOff && <p className="text-sm text-muted-foreground">{t('admin.settings.assistants.refused')}</p>}
          </div>
        }
      >
        <AnswerGroup<AssistantsAnswer>
          question={t('admin.settings.assistants.question')}
          value={answer}
          disabled={busy}
          options={[
            { value: 'anyone', label: t('admin.settings.assistants.anyone') },
            { value: 'off', label: t('admin.settings.assistants.noOne'), detail: t('admin.settings.assistants.noOneDetail') },
          ]}
          onChoose={(next) => setValue({ enabled: next === 'anyone' })}
        />
      </SettingCard>
    </form>
  )
}

/** Whether the server asks daily for a new Eigenpost version, so the Overview and a mail can say so. */
function VersionCheckCard({
  setting,
  onSaved,
}: {
  setting: Setting<VersionCheckSetting>
  onSaved: (setting: Setting<VersionCheckSetting>) => void
}) {
  const t = useT()
  const id = useId()
  const [value, setValue] = useState<VersionCheckSetting>(setting.value)
  const title = t('admin.settings.versionCheck.title')
  const { save, busy, error, field } = useSettingSave('versionCheck', title, onSaved)
  const dirty = !same(value, setting.value)

  return (
    <form
      noValidate
      onSubmit={(event) => {
        event.preventDefault()
        if (dirty) void save(value)
      }}
    >
      <LeaveGuard dirty={dirty && !busy} />
      <SettingCard id={id} title={title} error={error} errorField={field} bare footer={<SaveButton busy={busy} dirty={dirty} />}>
        <div className="flex items-center gap-3">
          <Switch id={`${id}-enabled`} checked={value.enabled} disabled={busy} onCheckedChange={(enabled: boolean) => setValue({ enabled })} />
          <Label htmlFor={`${id}-enabled`}>{t('admin.settings.versionCheck.label')}</Label>
        </div>
      </SettingCard>
    </form>
  )
}

/** An absolute `https` address, or `http` on this machine for development. */
function webmailUrlProblem(url: string): boolean {
  if (url === '') return false
  try {
    const parsed = new URL(url)
    if (parsed.protocol === 'https:') return false
    return !(parsed.protocol === 'http:' && (parsed.hostname === 'localhost' || parsed.hostname.endsWith('.localhost')))
  } catch {
    return true
  }
}

function WebmailCard({ setting, onSaved }: { setting: Setting<{ url: string }>; onSaved: (setting: Setting<{ url: string }>) => void }) {
  const t = useT()
  const id = useId()
  const stored = setting.value.url ?? ''
  const [url, setUrl] = useState(stored)
  const [invalid, setInvalid] = useState(false)
  const title = t('admin.settings.webmail.title')
  const { save, busy, error, field } = useSettingSave('webmail', title, onSaved)
  const dirty = url.trim() !== stored

  function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!dirty) return
    const trimmed = url.trim()
    if (webmailUrlProblem(trimmed)) {
      setInvalid(true)
      document.getElementById(`${id}-url`)?.focus()
      return
    }
    void save({ url: trimmed })
  }

  return (
    <form noValidate onSubmit={handleSubmit}>
      <LeaveGuard dirty={dirty && !busy} />
      <SettingCard
        id={id}
        anchor="webmail"
        title={title}
        unset={stored === ''}
        effect={t('admin.settings.webmail.effect')}
        warnUnset
        bare
        error={error}
        errorField={field}
        fieldId={() => `${id}-url`}
        footer={<SaveButton busy={busy} dirty={dirty} />}
      >
        <div className="flex flex-col gap-1.5">
          <Label htmlFor={`${id}-url`}>{t('admin.settings.webmail.url')}</Label>
          <Input
            id={`${id}-url`}
            type="url"
            dir="ltr"
            autoComplete="off"
            spellCheck={false}
            placeholder="https://mail.example.com"
            value={url}
            disabled={busy}
            aria-invalid={invalid}
            aria-describedby={invalid ? `${id}-url-error` : undefined}
            onChange={(event) => {
              setUrl(event.target.value)
              setInvalid(false)
            }}
          />
          {invalid && (
            <p id={`${id}-url-error`} role="alert" className="text-sm text-destructive">
              {t('admin.settings.webmail.invalid')}
            </p>
          )}
        </div>
      </SettingCard>
    </form>
  )
}

function AdminHostsCard({
  setting,
  webmailUrl,
  onSaved,
}: {
  setting: Setting<{ hosts: string[] }>
  webmailUrl: string
  onSaved: (setting: Setting<{ hosts: string[] }>) => void
}) {
  const t = useT()
  const id = useId()
  const info = useAppInfo()
  const addresses = info?.publicAddresses
  const rules: HostRules = {
    bundled: info?.bundled === true,
    webmailHosts: [hostOf(webmailUrl), hostOf(info?.webmailUrl)].filter((host) => host !== null),
  }
  const [hosts, setHosts] = useState<string[]>(setting.value.hosts ?? [])
  const [confirming, setConfirming] = useState<string | null>(null)
  const title = t('admin.settings.adminHosts.title')
  const { save, busy, error, field } = useSettingSave('adminHosts', title, onSaved, (err, sent) => hostsErrorText(err, sent.hosts))
  const dirty = !same(hosts, setting.value.hosts ?? [])
  const empty = hosts.length === 0

  return (
    <form
      noValidate
      onSubmit={(event) => {
        event.preventDefault()
        if (empty || !dirty) return
        // A list without the host in use stops the admin app opening here: asked first.
        const missing = leftOutHost(hosts, rules)
        if (missing !== null) setConfirming(missing)
        else void save({ hosts })
      }}
    >
      <SettingCard
        id={id}
        title={title}
        unset={(setting.value.hosts ?? []).length === 0}
        bare
        error={error}
        errorField={field}
        footer={
          <SaveButton busy={busy} dirty={dirty} reason={empty ? t('admin.hosts.needOne') : undefined} />
        }
      >
        <h2 className="text-base font-semibold">{t('admin.hosts.names')}</h2>
        <AdminHostsField hosts={hosts} rules={rules} onChange={setHosts} disabled={busy} />
        <AdminHostRecords hosts={hosts} addresses={addresses} heading="h3" />
        {/* The list as edited, so a new address is checked before it is saved, when it matters. */}
        <AdminHostReach hosts={hosts} heading="h3" />
      </SettingCard>
      <LeaveOutDialog
        host={confirming}
        hosts={hosts}
        onConfirm={async () => {
          // The card shows a failure, as for any other save.
          await save({ hosts })
        }}
        onClose={() => setConfirming(null)}
      />
    </form>
  )
}
