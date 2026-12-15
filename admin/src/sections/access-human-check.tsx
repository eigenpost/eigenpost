/**
 * The human check (Cloudflare Turnstile) on sign-in and the forgotten-password form: its site key and secret, filled
 * with the ones in force. The secret is never shown back; typing one replaces it. The server tries the secret with
 * Cloudflare before it keeps it. Saving with no site key turns the check off, once confirmed.
 */
import { useId, useState, type FormEvent } from 'react'
import { ApiError } from '@eigenpost/api'
import type { HumanCheckSetting, Setting } from '@eigenpost/api/types'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { ConfirmDialog } from '@/sections/admin-shared'
import { SaveButton, SettingCard } from '@/sections/settings-card'
import { useSettingSave } from '@/sections/settings-save'
import { adminErrorText } from '@/use-admin'
import { useT } from '@/i18n'

export function HumanCheckCard({ setting, onSaved }: { setting: Setting<HumanCheckSetting>; onSaved: (setting: Setting<HumanCheckSetting>) => void }) {
  const t = useT()
  const id = useId()
  const stored = setting.value
  const [siteKey, setSiteKey] = useState(stored.siteKey)
  const [secret, setSecret] = useState('')
  const [confirming, setConfirming] = useState(false)
  const title = t('admin.humanCheck.title')
  const { save, busy, error, field } = useSettingSave(
    'humanCheck',
    title,
    (next) => {
      setSiteKey(next.value.siteKey)
      setSecret('')
      onSaved(next)
    },
    (err) =>
      err instanceof ApiError && err.code === 'human_check_secret_failed' && err.problem === 'unreachable'
        ? t('admin.humanCheck.unreachable')
        : err instanceof ApiError && err.code === 'human_check_secret_failed'
          ? t('admin.humanCheck.refused')
          : adminErrorText(err, 'admin.settings.saveFailed'),
  )
  const on = stored.siteKey !== ''
  const dirty = siteKey.trim() !== stored.siteKey || secret !== ''
  const turningOff = on && siteKey.trim() === ''

  function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!dirty) return
    if (turningOff) {
      setConfirming(true)
      return
    }
    void save({ siteKey: siteKey.trim(), ...(secret === '' ? {} : { secret }) })
  }

  return (
    <form noValidate onSubmit={handleSubmit}>
      <SettingCard
        id={id}
        anchor="human-check"
        title={title}
        description={t('admin.humanCheck.description')}
        unset={!on}
        error={error}
        errorField={field}
        fieldId={(name) => `${id}-${name}`}
        footer={<SaveButton busy={busy} dirty={dirty} />}
      >
        <div className="grid gap-4 sm:grid-cols-2">
          <div className="flex min-w-0 flex-col gap-1.5">
            <Label htmlFor={`${id}-siteKey`}>{t('admin.humanCheck.siteKey')}</Label>
            <Input
              id={`${id}-siteKey`}
              dir="ltr"
              autoComplete="off"
              spellCheck={false}
              value={siteKey}
              disabled={busy}
              aria-invalid={field === 'siteKey'}
              onChange={(event) => setSiteKey(event.target.value)}
            />
          </div>
          <div className="flex min-w-0 flex-col gap-1.5">
            <Label htmlFor={`${id}-secret`}>{t('admin.humanCheck.secret')}</Label>
            <Input
              id={`${id}-secret`}
              type="password"
              dir="ltr"
              autoComplete="off"
              spellCheck={false}
              value={secret}
              disabled={busy || turningOff}
              aria-invalid={field === 'secret'}
              aria-describedby={stored.secretSet ? `${id}-secret-set` : undefined}
              onChange={(event) => setSecret(event.target.value)}
            />
            {stored.secretSet && (
              <p id={`${id}-secret-set`} className="text-xs text-muted-foreground">
                {t('admin.humanCheck.secretSet')}
              </p>
            )}
          </div>
        </div>
      </SettingCard>
      <ConfirmDialog
        open={confirming}
        title={t('admin.humanCheck.turnOffTitle')}
        confirm={t('admin.humanCheck.turnOff')}
        failed="admin.settings.saveFailed"
        onConfirm={async () => {
          await save({ siteKey: '' })
        }}
        onClose={() => setConfirming(false)}
      />
    </form>
  )
}
