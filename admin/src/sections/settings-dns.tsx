/**
 * The DNS provider Eigenpost publishes its records with: the provider, its plain fields, its one secret (sealed,
 * never shown again), what saving it found, and Disconnect. Saving checks the provider first.
 */
import { useId, useState } from 'react'
import { ApiError, getSettings, resetSetting } from '@eigenpost/api'
import type { DnsFields, DnsProvider, DnsSetting, DnsTokenProblem, DnsWarning, Setting } from '@eigenpost/api/types'
import { Button } from '@eigenpost/ui/components/button'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { Notice } from '@eigenpost/ui/components/notice'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@eigenpost/ui/components/select'
import { UnavailableIf } from '@eigenpost/ui/components/unavailable'
import { ConfirmDialog, Facts } from '@/sections/admin-shared'
import { SaveButton, SettingCard } from '@/sections/settings-card'
import { useSettingSave } from '@/sections/settings-save'
import { LeaveGuard } from '@/sections/access-rows'
import { useOfflineReason } from '@/offline'
import { adminErrorText } from '@/use-admin'
import { useT, type TranslationKey } from '@/i18n'

const NO_DNS: Setting<DnsSetting> = {
  value: { provider: '', fields: {}, tokenSet: false, zones: [], warnings: [] },
  source: 'default',
  fileSet: false,
}

type Provider = Exclude<DnsProvider, ''>

const KEY_ALGORITHMS = ['hmac-sha256', 'hmac-sha512', 'hmac-sha384', 'hmac-sha224', 'hmac-sha1'].map((value) => ({ value, label: value }))

/** Each provider's brand, plain fields with their defaults, and what its one secret is called. The one
 * without a brand is your own server (RFC 2136). */
const PROVIDERS: Record<Provider, { brand?: string; fields: Array<{ name: string; label: TranslationKey; initial: string }>; secret: TranslationKey; secretSet: TranslationKey }> = {
  cloudflare: { brand: 'Cloudflare', fields: [], secret: 'admin.dns.token', secretSet: 'admin.dns.tokenSet' },
  hetzner: { brand: 'Hetzner', fields: [], secret: 'admin.dns.token', secretSet: 'admin.dns.tokenSet' },
  route53: {
    brand: 'Amazon Route 53',
    fields: [
      { name: 'accessKeyId', label: 'admin.dns.field.accessKeyId', initial: '' },
      { name: 'region', label: 'admin.dns.field.region', initial: 'us-east-1' },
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
      { name: 'keyAlgorithm', label: 'admin.dns.field.keyAlgorithm', initial: 'hmac-sha256' },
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

/** `setting` is absent where the server answers no `dns` key: shown as not connected. */
export function DnsProviderCard({ setting = NO_DNS, onSaved }: { setting?: Setting<DnsSetting>; onSaved: (setting: Setting<DnsSetting>) => void }) {
  const t = useT()
  const id = useId()
  const offlineReason = useOfflineReason()
  const stored = setting.value
  const connected = stored.provider !== ''
  // Not connected, the picker starts on Cloudflare; that alone is no change.
  const initial: Provider = stored.provider === '' ? 'cloudflare' : stored.provider
  const [provider, setProvider] = useState<Provider>(initial)
  const [fields, setFields] = useState<DnsFields>(() => fieldsFor(provider, stored))
  const [token, setToken] = useState('')
  const [replacing, setReplacing] = useState(!stored.tokenSet)
  const label = (choice: Provider) => PROVIDERS[choice].brand ?? t('admin.dns.provider.rfc2136')
  const providerItems = PROVIDER_ORDER.map((value) => ({ value, label: label(value) }))
  const kind = PROVIDERS[provider]
  const [disconnecting, setDisconnecting] = useState(false)
  const title = t('admin.dns.title')
  const { save, busy, error, field } = useSettingSave('dns', title, onSaved, (err) =>
    err instanceof ApiError && err.code === 'dns_token_failed' && (err.problem === 'token' || err.problem === 'unreachable' || err.problem === 'no_zone')
      ? t(PROBLEM_TEXT[err.problem])
      : adminErrorText(err, 'admin.settings.saveFailed'),
  )
  const trimmed = Object.fromEntries(Object.entries(fields).map(([name, value]) => [name, value.trim()]))
  const dirty = provider !== initial || token.trim() !== '' || JSON.stringify(trimmed) !== JSON.stringify(fieldsFor(provider, stored))

  return (
    <form
      noValidate
      onSubmit={(event) => {
        event.preventDefault()
        if (dirty) void save({ provider, fields: trimmed, ...(token.trim() === '' ? {} : { token: token.trim() }) })
      }}
    >
      <LeaveGuard dirty={dirty && !busy} />
      <SettingCard
        id={id}
        anchor="dns"
        title={title}
        description={t('admin.dns.description')}
        unset={!connected}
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
                if (!isProvider(next) || next === provider) return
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
          {kind.fields.map((spec) => (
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
          ))}
          <div className="flex min-w-0 flex-col gap-1.5">
            <Label htmlFor={`${id}-token`}>{t(kind.secret)}</Label>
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
                <Button type="button" variant="outline" size="sm" disabled={busy} onClick={() => setReplacing(true)}>
                  {t('admin.providers.replace')}
                </Button>
              </div>
            )}
          </div>
        </div>
        {connected && stored.zones.length > 0 && (
          <Facts items={[{ label: t('admin.dns.zones'), value: <span dir="ltr">{stored.zones.join(', ')}</span> }]} />
        )}
        {stored.warnings.map((warning) => (
          <Notice key={warning} tone="warning">
            {t(WARNING_TEXT[warning])}
          </Notice>
        ))}
      </SettingCard>
      <ConfirmDialog
        open={disconnecting}
        title={t('admin.dns.disconnectTitle', { provider: isProvider(stored.provider) ? label(stored.provider) : stored.provider })}
        confirm={t('admin.dns.disconnect')}
        failed="admin.dns.disconnectFailed"
        onConfirm={async () => {
          await resetSetting('dns')
          // What is in force now comes from the server.
          onSaved((await getSettings()).dns ?? NO_DNS)
        }}
        onClose={() => setDisconnecting(false)}
      />
    </form>
  )
}
