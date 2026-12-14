/**
 * Certificates ordered by DNS proof and served by the mail server: each with its names, expiry and the last
 * failure, Add for new names (wildcards too) and Remove. Needs a DNS provider; without one the card shows
 * disabled with why. An order runs in the background: it shows here once served, so Refresh asks again.
 */
import { useCallback, useId, useState, type FormEvent } from 'react'
import { ApiError, addCertificate, listCertificates, removeCertificate } from '@eigenpost/api'
import type { DnsCertificate } from '@eigenpost/api/types'
import { Button } from '@eigenpost/ui/components/button'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { UnavailableIf } from '@eigenpost/ui/components/unavailable'
import { useNotify } from '@eigenpost/ui/lib/notify'
import { AdminListSkeleton, AdminLoadError, ConfirmDialog, EmptyLine, StatusBadge } from '@/sections/admin-shared'
import { SettingCard } from '@/sections/settings-card'
import { RefreshButton } from '@/data-table'
import { useOfflineReason } from '@/offline'
import { formatDay } from '@/format'
import { adminErrorText, useAdminLoad } from '@/use-admin'
import { useT } from '@/i18n'
import { FRAME } from '@/frame'

/** `a.example.com, *.example.com` or one per line, as typed. */
function namesOf(text: string): string[] {
  return text
    .split(/[\s,]+/)
    .map((name) => name.trim().toLowerCase())
    .filter((name) => name !== '')
}

export function CertificatesCard({ connected }: { connected: boolean }) {
  const t = useT()
  const id = useId()
  const notify = useNotify()
  const offlineReason = useOfflineReason()
  const load = useCallback(() => listCertificates(), [])
  const list = useAdminLoad(connected ? load : null)
  const [text, setText] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [removing, setRemoving] = useState<DnsCertificate | null>(null)
  const names = namesOf(text)
  const addReason = !connected ? t('admin.certificates.needsProvider') : (offlineReason ?? (names.length === 0 ? t('admin.certificates.needsName') : undefined))

  async function handleAdd(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (addReason !== undefined) return
    const startedAt = Date.now()
    setBusy(true)
    setError(null)
    try {
      await addCertificate(names)
      notify({ tone: 'success', text: t('admin.certificates.ordered'), startedAt })
      setText('')
      list.reload()
    } catch (err) {
      setError(
        err instanceof ApiError && err.code === 'name_not_in_zone' ? t('admin.certificates.notInZone') : adminErrorText(err, 'admin.certificates.addFailed'),
      )
    } finally {
      setBusy(false)
    }
  }

  return (
    <SettingCard
      id={id}
      anchor="certificates"
      title={t('admin.certificates.title')}
      error={error}
      errorField={error === null ? null : 'names'}
      fieldId={() => `${id}-names`}
    >
      <form noValidate className="flex flex-col gap-1.5" onSubmit={(event) => void handleAdd(event)}>
        <Label htmlFor={`${id}-names`}>{t('admin.certificates.names')}</Label>
        <div className="flex gap-2">
          <Input
            id={`${id}-names`}
            dir="ltr"
            autoComplete="off"
            spellCheck={false}
            className="min-w-0 flex-1"
            placeholder="*.example.com, example.com"
            value={text}
            disabled={!connected || busy}
            aria-invalid={error !== null}
            onChange={(event) => {
              setText(event.target.value)
              setError(null)
            }}
          />
          <UnavailableIf reason={addReason}>
            <Button type="submit" disabled={busy}>
              {busy ? t('admin.certificates.adding') : t('admin.certificates.add')}
            </Button>
          </UnavailableIf>
        </div>
        {!connected && <p className="text-sm text-muted-foreground">{t('admin.certificates.needsProvider')}</p>}
      </form>

      {connected && (
        <div className="flex flex-col gap-2">
          <div className="flex justify-end">
            <RefreshButton loadedAt={list.loadedAt} loading={list.loading} onRefresh={list.reload} />
          </div>
          {list.error !== null && <AdminLoadError error={list.error} fallback="admin.certificates.loadFailed" onRetry={list.reload} />}
          {list.data === null && list.error === null && <AdminListSkeleton rows={1} />}
          {list.data !== null && list.data.length === 0 && <EmptyLine>{t('admin.certificates.none')}</EmptyLine>}
          {list.data !== null && list.data.length > 0 && (
            <ul aria-label={t('admin.certificates.title')} className={`${FRAME} flex flex-col divide-y`}>
              {list.data.map((certificate) => (
                <li key={certificate.names.join(' ')} className="flex flex-col gap-1 px-3 py-2.5">
                  <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
                    <code dir="ltr" className="min-w-0 flex-1 font-mono text-sm break-all">
                      {certificate.names.join(', ')}
                    </code>
                    {certificate.lastError && <StatusBadge tone="bad">{t('admin.certificates.failing')}</StatusBadge>}
                    {certificate.notAfter && (
                      <span className="text-sm text-muted-foreground tabular-nums">{t('admin.certificates.expires', { date: formatDay(certificate.notAfter) })}</span>
                    )}
                    <UnavailableIf reason={offlineReason}>
                      <Button type="button" variant="outline" size="sm" onClick={() => setRemoving(certificate)}>
                        {t('admin.removeEllipsis')}
                      </Button>
                    </UnavailableIf>
                  </div>
                  {certificate.lastError && <p className="text-sm break-words text-destructive">{certificate.lastError}</p>}
                </li>
              ))}
            </ul>
          )}
        </div>
      )}

      <ConfirmDialog
        open={removing !== null}
        title={t('admin.certificates.removeTitle', { name: removing?.names[0] ?? '' })}
        confirm={t('admin.remove')}
        failed="admin.certificates.removeFailed"
        onConfirm={async () => {
          if (removing === null || removing.names[0] === undefined) return
          await removeCertificate(removing.names[0])
          list.reload()
        }}
        onClose={() => setRemoving(null)}
      />
    </SettingCard>
  )
}
