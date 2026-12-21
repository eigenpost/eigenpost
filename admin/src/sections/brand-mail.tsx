/**
 * A brand's system mail as its recipient reads it: a message picked, its subject, the HTML beside the plain
 * text, and Send to me. It shows the brand as saved (docs/api/system-mail.md, "Brand editor preview").
 */
import { useCallback, useMemo, useState } from 'react'
import { ApiError, listBrandMailKinds, previewBrandMail, sendBrandMail } from '@eigenpost/api'
import { Button } from '@eigenpost/ui/components/button'
import { Spinner } from '@eigenpost/ui/components/spinner'
import { Label } from '@eigenpost/ui/components/label'
import { Notice } from '@eigenpost/ui/components/notice'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@eigenpost/ui/components/select'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { UnavailableIf } from '@eigenpost/ui/components/unavailable'
import { FRAME } from '@/frame'
import { useOfflineReason } from '@/offline'
import { AdminLoadError, EmptyLine, SectionHeading } from '@/sections/admin-shared'
import { STAGE_TEXT } from '@/sections/settings-sender'
import { useAdministratorAddress } from '@/administrator-address'
import { adminErrorText, useAdminLoad } from '@/use-admin'
import { useT, type Translate, type TranslationKey } from '@/i18n'

/** Each kind's name; a kind the server adds later shows as its own name. */
const KIND_LABEL: Record<string, TranslationKey> = {
  appPasswordCreated: 'admin.brand.mail.kind.appPasswordCreated',
  confirmRecovery: 'admin.brand.mail.kind.confirmRecovery',
  factorAdded: 'admin.brand.mail.kind.factorAdded',
  factorRemoved: 'admin.brand.mail.kind.factorRemoved',
  factorsReset: 'admin.brand.mail.kind.factorsReset',
  invitation: 'admin.brand.mail.kind.invitation',
  invitationAccepted: 'admin.brand.mail.kind.invitationAccepted',
  newSignIn: 'admin.brand.mail.kind.newSignIn',
  newVersion: 'admin.brand.mail.kind.newVersion',
  passwordChanged: 'admin.brand.mail.kind.passwordChanged',
  recoveryAddressChanged: 'admin.brand.mail.kind.recoveryAddressChanged',
  recoveryCodesCreated: 'admin.brand.mail.kind.recoveryCodesCreated',
  reset: 'admin.brand.mail.kind.reset',
  resetNotice: 'admin.brand.mail.kind.resetNotice',
  setPassword: 'admin.brand.mail.kind.setPassword',
  test: 'admin.brand.mail.kind.test',
  twoFactorOn: 'admin.brand.mail.kind.twoFactorOn',
  twoFactorOff: 'admin.brand.mail.kind.twoFactorOff',
  verificationCode: 'admin.brand.mail.kind.verificationCode',
}

/** The kind shown first: the password reset, the mail most people get, when this install makes it. */
const FIRST_KIND = 'reset'

const BODY_HEIGHT = 'h-[32rem]'

function sendErrorText(err: unknown, t: Translate): string {
  if (err instanceof ApiError && err.code === 'too_many_attempts') return t('admin.brand.mail.tooMany')
  if (err instanceof ApiError && err.code === 'unsupported') return t('admin.brand.mail.noSender')
  if (err instanceof ApiError && err.code === 'system_mail_failed' && err.stage !== undefined) return t(STAGE_TEXT[err.stage])
  return adminErrorText(err, 'admin.settings.systemMail.testFailed')
}

export function BrandMail({ id, brandId, unsaved }: { id: string; brandId: string | null; unsaved: boolean }) {
  const t = useT()
  const offlineReason = useOfflineReason()
  const administrator = useAdministratorAddress(null)
  const kinds = useAdminLoad(useMemo(() => (brandId === null ? null : () => listBrandMailKinds(brandId)), [brandId]))
  const [picked, setPicked] = useState<string | null>(null)
  const kind = picked ?? (kinds.data?.includes(FIRST_KIND) ? FIRST_KIND : (kinds.data?.[0] ?? null))
  const preview = useAdminLoad(useMemo(() => (brandId === null || kind === null ? null : () => previewBrandMail(brandId, { kind })), [brandId, kind]))
  const [sending, setSending] = useState(false)
  const [answer, setAnswer] = useState<{ ok: true } | { ok: false; text: string } | null>(null)

  const label = useCallback((value: string) => (KIND_LABEL[value] === undefined ? value : t(KIND_LABEL[value])), [t])
  const choices = (kinds.data ?? []).map((value) => ({ value, label: label(value) })).sort((a, b) => a.label.localeCompare(b.label))

  async function send() {
    if (brandId === null || kind === null) return
    setSending(true)
    setAnswer(null)
    try {
      await sendBrandMail(brandId, { kind })
      setAnswer({ ok: true })
    } catch (err) {
      setAnswer({ ok: false, text: sendErrorText(err, t) })
    } finally {
      setSending(false)
    }
  }

  const sendReason = offlineReason ?? (brandId === null ? t('admin.brand.mail.saveFirst') : undefined)

  return (
    <section aria-labelledby={`${id}-title`} className="@container flex flex-col gap-4">
      <SectionHeading id={`${id}-title`} title={t('admin.brand.mail.title')} />

      <div className="flex flex-wrap items-end gap-3">
        <div className="flex w-full max-w-xs flex-col gap-1.5">
          <Label htmlFor={`${id}-kind`}>{t('admin.brand.mail.kind')}</Label>
          <Select
            value={kind}
            items={choices}
            disabled={choices.length === 0}
            onValueChange={(value) => {
              setPicked(value)
              setAnswer(null)
            }}
          >
            <SelectTrigger id={`${id}-kind`} className="w-full">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {choices.map((item) => (
                <SelectItem key={item.value} value={item.value}>
                  {item.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
        <UnavailableIf reason={sendReason}>
          <Button type="button" variant="outline" disabled={sending || kind === null} onClick={() => void send()}>
            {sending && <Spinner data-icon="inline-start" />}
            {sending ? t('admin.settings.systemMail.sending') : t('admin.brand.mail.sendToMe')}
          </Button>
        </UnavailableIf>
        {answer?.ok === true && (
          <p role="status" className="basis-full text-sm break-words text-success">
            {administrator ? t('admin.settings.systemMail.testSent', { address: administrator }) : t('admin.settings.systemMail.testSentAnywhere')}
          </p>
        )}
        {answer?.ok === false && (
          <Notice tone="danger" className="basis-full">
            {answer.text}
          </Notice>
        )}
      </div>

      {brandId === null && <EmptyLine>{t('admin.brand.mail.saveFirst')}</EmptyLine>}
      {kinds.error !== null && <AdminLoadError error={kinds.error} fallback="admin.brand.mail.loadFailed" onRetry={kinds.reload} />}
      {preview.error !== null && <AdminLoadError error={preview.error} fallback="admin.brand.mail.loadFailed" onRetry={preview.reload} />}
      {brandId !== null && kinds.error === null && preview.error === null && (
        <div className={FRAME} aria-busy={preview.data === null || undefined}>
          <div className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1 border-b px-4 py-3">
            <div className="flex min-w-0 items-baseline gap-2 text-sm">
              <span className="text-muted-foreground">{t('admin.outgoing.subject')}</span>
              {preview.data === null ? <Skeleton className="h-4 w-48 self-center" /> : <span dir="auto" className="min-w-0 font-medium break-words">{preview.data.subject}</span>}
            </div>
            {unsaved && <p className="text-xs text-muted-foreground">{t('admin.brand.mail.asSaved')}</p>}
          </div>
          <div className="grid divide-y @3xl:grid-cols-2 @3xl:divide-x @3xl:divide-y-0">
            <div className="flex min-w-0 flex-col">
              <h3 className="border-b px-4 py-2 text-xs font-medium text-muted-foreground">{t('admin.brand.mail.html')}</h3>
              {preview.data === null ? (
                <Skeleton className={`${BODY_HEIGHT} rounded-none`} />
              ) : (
                // No scripts, no forms, no same origin: the mail can't reach the admin app.
                <iframe title={t('admin.brand.mail.html')} sandbox="" referrerPolicy="no-referrer" srcDoc={preview.data.html} className={`block ${BODY_HEIGHT} w-full`} />
              )}
            </div>
            <div className="flex min-w-0 flex-col">
              <h3 className="border-b px-4 py-2 text-xs font-medium text-muted-foreground">{t('admin.brand.mail.text')}</h3>
              {preview.data === null ? (
                <Skeleton className={`${BODY_HEIGHT} rounded-none`} />
              ) : (
                <pre dir="auto" tabIndex={0} aria-label={t('admin.brand.mail.text')} className={`${BODY_HEIGHT} overflow-auto px-4 py-3 font-mono text-sm break-words whitespace-pre-wrap outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset`}>
                  {preview.data.text}
                </pre>
              )}
            </div>
          </div>
        </div>
      )}
    </section>
  )
}
