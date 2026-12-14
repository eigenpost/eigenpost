/**
 * The DNS provider Eigenpost publishes its records with: the provider, its plain fields, its one secret (sealed,
 * never shown again), what saving it found, and Disconnect. Saving checks the provider first. Manual, the
 * first choice, has no provider: it lists the zones to download as zone files, and saving it disconnects.
 */
import { useId, useState } from 'react'
import { FileTextIcon } from 'lucide-react'
import { ApiError, getSettings, listDnsZones, resetSetting } from '@eigenpost/api'
import type { DnsFields, DnsProvider, DnsSetting, DnsTokenProblem, DnsWarning, Setting } from '@eigenpost/api/types'
import { Button } from '@eigenpost/ui/components/button'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { Notice } from '@eigenpost/ui/components/notice'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@eigenpost/ui/components/select'
import { UnavailableIf } from '@eigenpost/ui/components/unavailable'
import { AdminListSkeleton, AdminLoadError, ConfirmDialog, Facts } from '@/sections/admin-shared'
import { ZoneFileButton } from '@/sections/domain-health'
import { MoreOptions } from '@/brand-fields'
import { SaveButton, SettingCard } from '@/sections/settings-card'
import { useSettingSave } from '@/sections/settings-save'
import { EntryList, EntryName, LeaveGuard } from '@/sections/access-rows'
import { useOfflineReason } from '@/offline'
import { adminErrorText, useAdminLoad } from '@/use-admin'
import { useT, type TranslationKey } from '@/i18n'

const NO_DNS: Setting<DnsSetting> = {
  value: { provider: '', fields: {}, tokenSet: false, zones: [], warnings: [] },
  source: 'default',
  fileSet: false,
}

type Provider = Exclude<DnsProvider, ''>
type Choice = Provider | 'manual'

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

const CHOICE_ORDER: Choice[] = ['manual', ...(Object.keys(PROVIDERS) as Provider[])]

function isProvider(value: unknown): value is Provider {
  return typeof value === 'string' && Object.hasOwn(PROVIDERS, value)
}

/** A provider's fields: the stored ones for the stored provider, else its defaults. Manual has none. */
function fieldsFor(provider: Choice, stored: DnsSetting): DnsFields {
  if (provider === 'manual') return {}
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

/** `setting` is absent where the server answers no `dns` key: shown as not connected. */
export function DnsProviderCard({ setting = NO_DNS, onSaved }: { setting?: Setting<DnsSetting>; onSaved: (setting: Setting<DnsSetting>) => void }) {
  const t = useT()
  const id = useId()
  const offlineReason = useOfflineReason()
  const stored = setting.value
  const connected = stored.provider !== ''
  // Not connected, the picker starts on Manual; that alone is no change.
  const initial: Choice = stored.provider === '' ? 'manual' : stored.provider
  const [provider, setProvider] = useState<Choice>(initial)
  const [fields, setFields] = useState<DnsFields>(() => fieldsFor(provider, stored))
  const [token, setToken] = useState('')
  const [replacing, setReplacing] = useState(!stored.tokenSet)
  const label = (choice: Choice) => (choice === 'manual' ? t('admin.dns.provider.manual') : (PROVIDERS[choice].brand ?? t('admin.dns.provider.rfc2136')))
  const providerItems = CHOICE_ORDER.map((value) => ({ value, label: label(value) }))
  const kind = provider === 'manual' ? null : PROVIDERS[provider]
  const zones = useAdminLoad(provider === 'manual' ? listDnsZones : null)
  const [disconnecting, setDisconnecting] = useState(false)
  const [switching, setSwitching] = useState(false)
  const [moreOpen, setMoreOpen] = useState(false)
  const title = t('admin.dns.title')
  const { save, busy, error, field } = useSettingSave('dns', title, onSaved, (err) =>
    err instanceof ApiError && err.code === 'dns_token_failed' && (err.problem === 'token' || err.problem === 'unreachable' || err.problem === 'no_zone')
      ? t(PROBLEM_TEXT[err.problem])
      : adminErrorText(err, 'admin.settings.saveFailed'),
  )
  const trimmed = Object.fromEntries(Object.entries(fields).map(([name, value]) => [name, value.trim()]))
  const dirty = provider !== initial || token.trim() !== '' || JSON.stringify(trimmed) !== JSON.stringify(fieldsFor(provider, stored))
  const update = (to: Provider) => save({ provider: to, fields: trimmed, ...(token.trim() === '' ? {} : { token: token.trim() }) })
  const moreFields = kind?.fields.filter((spec) => spec.more) ?? []
  const moreSet = moreFields.filter((spec) => (fields[spec.name] ?? spec.initial) !== spec.initial).length
  // A refused field under More options opens it.
  const moreShown = moreOpen || moreFields.some((spec) => field === `fields.${spec.name}`)

  const fieldInput = (spec: (typeof PROVIDERS)[Provider]['fields'][number]) => (
    <div key={`${provider}-${spec.name}`} className="flex min-w-0 flex-col gap-1.5">
      <Label htmlFor={`${id}-fields.${spec.name}`}>{t(spec.label)}</Label>
      {spec.name === 'keyAlgorithm' ? (
        <Select
          value={fields[spec.name] ?? spec.initial}
          items={KEY_ALGORITHMS}
          disabled={busy}
          onValueChange={(next) => {
            if (typeof next === 'string') setFields((current) => ({ ...current, [spec.name]: next }))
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
          }}
        />
      )}
    </div>
  )

  return (
    <form
      noValidate
      onSubmit={(event) => {
        event.preventDefault()
        if (!dirty) return
        // Manual over a connected provider is disconnecting it, and another provider moves the records and
        // certificates there: both asked first.
        if (provider === 'manual') setDisconnecting(true)
        else if (connected && provider !== stored.provider) setSwitching(true)
        else void update(provider)
      }}
    >
      <LeaveGuard dirty={dirty && !busy} />
      <SettingCard
        id={id}
        anchor="dns"
        title={title}
        description={t('admin.dns.description')}
        unset={!connected && provider !== 'manual'}
        error={error}
        errorField={field}
        fieldId={(name) => (name === 'token' || name.startsWith('fields.') ? `${id}-${name}` : undefined)}
        footer={
          <>
            <SaveButton busy={busy} dirty={dirty} />
            {connected && (
              <UnavailableIf reason={offlineReason}>
                <Button type="button" variant="outline" disabled={busy} onClick={() => setDisconnecting(true)}>
                  {t('admin.dns.disconnect')}
                </Button>
              </UnavailableIf>
            )}
          </>
        }
      >
        <div className="grid gap-4 sm:grid-cols-2">
          <div className="flex min-w-0 flex-col gap-1.5">
            <Label htmlFor={`${id}-provider`}>{t('admin.dns.provider')}</Label>
            <Select
              value={provider}
              items={providerItems}
              disabled={busy}
              onValueChange={(next) => {
                if (!(next === 'manual' || isProvider(next)) || next === provider) return
                setProvider(next)
                setFields(fieldsFor(next, stored))
                setToken('')
                // Another provider needs its own secret; back on the stored one, the stored secret stands.
                setReplacing(next !== stored.provider || !stored.tokenSet)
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
        </div>
        {kind === null && (
          <>
            {zones.error !== null && <AdminLoadError error={zones.error} fallback="admin.dns.zonesLoadFailed" onRetry={zones.reload} />}
            {zones.data === null && zones.error === null && <AdminListSkeleton rows={1} />}
            {zones.data !== null && (
              <EntryList
                title={t('admin.dns.zones')}
                entries={zones.data.map(({ zone, records }) => ({
                  key: zone,
                  name: <EntryName match={zone} />,
                  label: zone,
                  detail: t('admin.dns.zoneRecords', { count: records }),
                  icon: FileTextIcon,
                  fixed: <ZoneFileButton zone={zone} label={t('admin.dns.zoneFileFor', { zone })} />,
                }))}
                empty={t('admin.dns.noZones')}
                disabled={busy}
                // Every row's action is its download; nothing on it is removed.
                onRemove={() => undefined}
              />
            )}
          </>
        )}
        {kind !== null && (
          <div className="grid gap-4 sm:grid-cols-2">
            {kind.fields.filter((spec) => !spec.more).map(fieldInput)}
            <div className="flex min-w-0 flex-col gap-1.5">
              <Label id={`${id}-token-label`} htmlFor={replacing ? `${id}-token` : undefined}>
                {t(kind.secret)}
              </Label>
              {replacing ? (
                <div className="flex gap-2">
                  <Input
                    id={`${id}-token`}
                    type="password"
                    autoComplete="off"
                    spellCheck={false}
                    className="min-w-0 flex-1"
                    value={token}
                    disabled={busy}
                    aria-invalid={field === 'token'}
                    onChange={(event) => setToken(event.target.value)}
                  />
                  {stored.tokenSet && provider === stored.provider && (
                    <Button
                      type="button"
                      variant="ghost"
                      disabled={busy}
                      onClick={() => {
                        setReplacing(false)
                        setToken('')
                      }}
                    >
                      {t('common.cancel')}
                    </Button>
                  )}
                </div>
              ) : (
                <div className="flex h-8 items-center gap-3 pointer-coarse:h-11">
                  <span id={`${id}-token`} className="flex-1 text-sm text-muted-foreground">
                    {t(kind.secretSet)}
                  </span>
                  <Button
                    id={`${id}-token-replace`}
                    type="button"
                    variant="outline"
                    size="sm"
                    aria-labelledby={`${id}-token-replace ${id}-token-label`}
                    disabled={busy}
                    onClick={() => setReplacing(true)}
                  >
                    {t('admin.providers.replace')}
                  </Button>
                </div>
              )}
            </div>
          </div>
        )}
        {moreFields.length > 0 && (
          <MoreOptions id={`${id}-more`} open={moreShown} onOpenChange={setMoreOpen} count={moreSet}>
            <div className="grid gap-4 sm:grid-cols-2">{moreFields.map(fieldInput)}</div>
          </MoreOptions>
        )}
        {kind !== null && connected && stored.zones.length > 0 && (
          <Facts items={[{ label: t('admin.dns.zones'), value: <span dir="ltr">{stored.zones.join(', ')}</span> }]} />
        )}
        {kind !== null && stored.warnings.map((warning) => (
          <Notice key={warning} tone="warning">
            {t(WARNING_TEXT[warning])}
          </Notice>
        ))}
      </SettingCard>
      <ConfirmDialog
        open={disconnecting}
        title={t('admin.dns.disconnectTitle', { provider: isProvider(stored.provider) ? label(stored.provider) : stored.provider })}
        body={t('admin.dns.disconnectBody')}
        confirm={t('admin.dns.disconnect')}
        failed="admin.dns.disconnectFailed"
        onConfirm={async () => {
          await resetSetting('dns')
          // What is in force now comes from the server.
          onSaved((await getSettings()).dns ?? NO_DNS)
        }}
        onClose={() => setDisconnecting(false)}
      />
      <ConfirmDialog
        open={switching}
        title={t('admin.dns.switchTitle', { from: isProvider(stored.provider) ? label(stored.provider) : stored.provider, to: label(provider) })}
        confirm={t('admin.dns.switch')}
        destructive={false}
        failed="admin.settings.saveFailed"
        onConfirm={async () => {
          if (provider !== 'manual') await update(provider)
        }}
        onClose={() => setSwitching(false)}
      />
    </form>
  )
}
