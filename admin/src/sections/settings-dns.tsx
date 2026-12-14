/**
 * The DNS provider Eigenpost publishes its records with: the provider, its API token (sealed, never shown
 * again), what saving it found, and Disconnect. Saving checks the token first.
 */
import { useId, useState } from 'react'
import { ApiError, getSettings, resetSetting } from '@eigenpost/api'
import type { DnsProvider, DnsSetting, DnsTokenProblem, DnsWarning, Setting } from '@eigenpost/api/types'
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
  value: { provider: '', tokenSet: false, zones: [], warnings: [] },
  source: 'default',
  fileSet: false,
}

const PROVIDERS = [{ value: 'cloudflare', label: 'Cloudflare' }] as const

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
  const [provider, setProvider] = useState<Exclude<DnsProvider, ''>>(stored.provider === '' ? 'cloudflare' : stored.provider)
  const [token, setToken] = useState('')
  const [replacing, setReplacing] = useState(!stored.tokenSet)
  const [disconnecting, setDisconnecting] = useState(false)
  const title = t('admin.dns.title')
  const { save, busy, error, field } = useSettingSave('dns', title, onSaved, (err) =>
    err instanceof ApiError && err.code === 'dns_token_failed' && (err.problem === 'token' || err.problem === 'unreachable' || err.problem === 'no_zone')
      ? t(PROBLEM_TEXT[err.problem])
      : adminErrorText(err, 'admin.settings.saveFailed'),
  )
  // A new token is the only change while Cloudflare is the one provider.
  const dirty = token.trim() !== ''

  return (
    <form
      noValidate
      onSubmit={(event) => {
        event.preventDefault()
        if (dirty) void save({ provider, token: token.trim() })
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
        fieldId={(name) => (name === 'token' ? `${id}-token` : undefined)}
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
              items={PROVIDERS}
              disabled={busy}
              onValueChange={(next) => {
                if (next === 'cloudflare') setProvider(next)
              }}
            >
              <SelectTrigger id={`${id}-provider`} className="w-full">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {PROVIDERS.map((choice) => (
                  <SelectItem key={choice.value} value={choice.value}>
                    {choice.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
          <div className="flex min-w-0 flex-col gap-1.5">
            <Label htmlFor={`${id}-token`}>{t('admin.dns.token')}</Label>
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
                {stored.tokenSet && (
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
                  {t('admin.dns.tokenSet')}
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
        title={t('admin.dns.disconnectTitle', { provider: PROVIDERS.find((choice) => choice.value === stored.provider)?.label ?? stored.provider })}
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
