/**
 * Certificates ordered by DNS proof and served by the mail server, as a list made from its field: typing a name
 * (wildcards too) offers to order it; each row has its expiry or the last failure, and Remove asks first. Needs a
 * DNS provider; without one the list shows disabled with why. An order runs in the background: Refresh asks again.
 */
import { useCallback, useId, useState } from 'react'
import { ShieldCheckIcon, ShieldPlusIcon } from 'lucide-react'
import { ApiError, addCertificate, listCertificates, removeCertificate } from '@eigenpost/api'
import type { DnsCertificate } from '@eigenpost/api/types'
import { useNotify } from '@eigenpost/ui/lib/notify'
import { AdminListSkeleton, AdminLoadError, ConfirmDialog } from '@/sections/admin-shared'
import { EntryField, EntryList, EntryName, type ListEntry } from '@/sections/access-rows'
import { SettingCard } from '@/sections/settings-card'
import { RefreshButton } from '@/data-table'
import { useOfflineReason } from '@/offline'
import { formatDay } from '@/format'
import { adminErrorText, useAdminLoad } from '@/use-admin'
import { useT } from '@/i18n'

/** A name a certificate can be ordered for: a host, or a wildcard one label deep (`*.example.com`). */
const NAME = /^(\*\.)?([a-z0-9](?:[a-z0-9-]*[a-z0-9])?\.)+[a-z][a-z0-9-]*[a-z0-9]$/

export function CertificatesCard({ connected }: { connected: boolean }) {
  const t = useT()
  const id = useId()
  const notify = useNotify()
  const offlineReason = useOfflineReason()
  const load = useCallback(() => listCertificates(), [])
  const list = useAdminLoad(connected ? load : null)
  const [draft, setDraft] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [removing, setRemoving] = useState<DnsCertificate | null>(null)
  const certificates = list.data ?? []
  const typed = draft.trim().toLowerCase().replace(/\.$/, '')
  const taken = certificates.some((certificate) => certificate.names.includes(typed))
  const offer: ListEntry[] =
    NAME.test(typed) && !taken ? [{ key: typed, name: <EntryName match={typed} />, label: typed, detail: t('admin.certificates.order'), icon: ShieldPlusIcon }] : []
  const none = typed === '' ? t('admin.certificates.typeName') : taken ? t('admin.certificates.taken') : t('admin.certificates.notName')

  async function order(name: string) {
    const startedAt = Date.now()
    setBusy(true)
    setError(null)
    try {
      await addCertificate([name])
      notify({ tone: 'success', text: t('admin.certificates.ordered'), startedAt })
      list.reload()
    } catch (err) {
      setError(err instanceof ApiError && err.code === 'name_not_in_zone' ? t('admin.certificates.notInZone') : adminErrorText(err, 'admin.certificates.addFailed'))
    } finally {
      setBusy(false)
    }
  }

  const entries: ListEntry[] = certificates.map((certificate) => {
    const name = certificate.names.join(', ')
    return {
      key: certificate.names[0] ?? name,
      name: <EntryName match={name} />,
      label: name,
      icon: ShieldCheckIcon,
      detail:
        certificate.notAfter !== null ? (
          <span className="tabular-nums">{t('admin.certificates.expires', { date: formatDay(certificate.notAfter) })}</span>
        ) : certificate.lastError === null ? (
          t('admin.certificates.ordering')
        ) : undefined,
      problem: certificate.lastError ?? undefined,
    }
  })
  const reason = connected ? offlineReason : t('admin.certificates.needsProvider')

  return (
    <SettingCard
      id={id}
      anchor="certificates"
      title={t('admin.certificates.title')}
      description={t('admin.certificates.description')}
      error={error}
      errorField={error === null ? null : 'names'}
      fieldId={() => `${id}-names`}
    >
      {connected && list.error !== null && <AdminLoadError error={list.error} fallback="admin.certificates.loadFailed" onRetry={list.reload} />}
      {connected && list.data === null && list.error === null ? (
        <AdminListSkeleton rows={1} />
      ) : (
        <div className="flex flex-col gap-2">
          {connected && (
            <div className="flex justify-end">
              <RefreshButton loadedAt={list.loadedAt} loading={list.loading} onRefresh={list.reload} />
            </div>
          )}
          <EntryList
            title={t('admin.certificates.title')}
            entries={entries}
            empty={connected ? t('admin.certificates.none') : undefined}
            disabled={busy || reason !== undefined}
            describedBy={reason === undefined ? undefined : `${id}-reason`}
            onRemove={(key) => setRemoving(certificates.find((certificate) => certificate.names[0] === key) ?? null)}
            field={
              <EntryField
                label={t('admin.certificates.add')}
                placeholder="*.example.com"
                value={draft}
                choices={offer}
                none={none}
                disabled={busy || reason !== undefined}
                describedBy={reason === undefined ? undefined : `${id}-reason`}
                onChange={(next) => {
                  setDraft(next)
                  setError(null)
                }}
                onPick={(name) => void order(name)}
              />
            }
          />
          {reason !== undefined && (
            <p id={`${id}-reason`} className="text-sm text-muted-foreground">
              {reason}
            </p>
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
