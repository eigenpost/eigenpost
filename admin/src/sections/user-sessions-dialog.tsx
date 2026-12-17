/**
 * One person's sessions signed in now: device, last address and how long ago it was active, each with Sign out
 * (asked first). From their row on the People page in a dialog, whose Sign out everywhere hands back to the
 * page's own confirmation; on their mailbox's Security tab as a section with Sign out everywhere of its own. The
 * administrator's own session has no Sign out: that is signing out.
 */
import { useCallback, useId, useState } from 'react'
import { ApiError, endUserSession, listUserSessions, listUsers, signOutUser } from '@eigenpost/api'
import type { AdminUser, MySession } from '@eigenpost/api/types'
import { useSession } from '@eigenpost/session/use-session'
import { Button } from '@eigenpost/ui/components/button'
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@eigenpost/ui/components/dialog'
import { useNotify } from '@eigenpost/ui/lib/notify'
import { FRAME } from '@/frame'
import { AdminListSkeleton, AdminLoadError, Age, ConfirmDialog, EmptyLine, SectionHeading, StatusBadge } from '@/sections/admin-shared'
import { useAdminLoad } from '@/use-admin'
import { useT } from '@/i18n'

/** The person's sessions, each with Sign out. */
function SessionList({ user }: { user: AdminUser }) {
  const t = useT()
  const notify = useNotify()
  const load = useCallback(() => listUserSessions(user.id), [user.id])
  const { data, error, reload } = useAdminLoad(load)
  const [ending, setEnding] = useState<MySession | null>(null)
  const [endingKept, setEndingKept] = useState<MySession | null>(null)
  if (ending !== null && ending !== endingKept) setEndingKept(ending)

  const deviceName = (session: MySession) => session.device || t('admin.users.unknownDevice')

  async function endOne() {
    if (ending === null) return
    const startedAt = Date.now()
    try {
      await endUserSession(user.id, ending.id)
    } catch (err) {
      // Ended meanwhile: the outcome asked for holds.
      if (!(err instanceof ApiError && err.status === 404)) throw err
    }
    reload()
    notify({ tone: 'success', text: t('admin.users.done'), startedAt })
  }

  return (
    <>
      {error !== null && <AdminLoadError error={error} fallback="admin.users.sessionsFailed" onRetry={reload} />}
      {data === null && error === null && <AdminListSkeleton rows={2} />}
      {data !== null && data.length === 0 && <EmptyLine>{t('admin.users.noSessions')}</EmptyLine>}
      {data !== null && data.length > 0 && (
        <ul className={`${FRAME} flex flex-col divide-y`} aria-label={t('admin.users.sessions')}>
          {data.map((session) => (
            <li key={session.id} className="flex items-center justify-between gap-3 px-3 py-2.5">
              <div className="flex min-w-0 flex-col gap-0.5">
                <span className="flex flex-wrap items-center gap-2 text-sm font-medium">
                  {deviceName(session)}
                  {session.current && <StatusBadge tone="neutral">{t('admin.users.thisSession')}</StatusBadge>}
                </span>
                <span className="text-xs break-all text-muted-foreground">
                  {session.lastAddress !== '' && <span className="tabular-nums">{session.lastAddress} · </span>}
                  <Age at={session.lastActiveAt} />
                </span>
              </div>
              {!session.current && (
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  className="shrink-0"
                  aria-label={t('admin.users.endSessionNamed', { device: deviceName(session) })}
                  onClick={() => setEnding(session)}
                >
                  {t('admin.signOut')}
                </Button>
              )}
            </li>
          ))}
        </ul>
      )}
      <ConfirmDialog
        open={ending !== null}
        title={t('admin.users.endSessionTitle', { device: endingKept === null ? '' : deviceName(endingKept) })}
        confirm={t('admin.signOut')}
        failed="admin.users.actionFailed"
        onConfirm={endOne}
        onClose={() => setEnding(null)}
      />
    </>
  )
}

export function UserSessionsDialog({
  user,
  onClose,
  onSignOutEverywhere,
}: {
  /** Whose sessions; `null` closes the dialog. */
  user: AdminUser | null
  onClose: () => void
  onSignOutEverywhere: (user: AdminUser) => void
}) {
  const t = useT()
  // The person stays while the dialog animates closed.
  const [kept, setKept] = useState(user)
  if (user !== null && user !== kept) setKept(user)

  return (
    <Dialog
      open={user !== null}
      onOpenChange={(next) => {
        if (!next) onClose()
      }}
    >
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle className="break-words">{t('admin.users.sessionsTitle', { address: kept?.address ?? '' })}</DialogTitle>
        </DialogHeader>

        {kept !== null && <SessionList user={kept} />}

        <DialogFooter>
          <Button type="button" variant="outline" onClick={onClose}>
            {t('common.close')}
          </Button>
          <Button
            type="button"
            variant="destructive"
            onClick={() => {
              if (kept !== null) onSignOutEverywhere(kept)
            }}
          >
            {t('admin.users.signOut')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

/** A mailbox's sessions on its Security tab: the person with its address, if they ever signed in here. */
export function MailboxSessions({ address }: { address: string }) {
  const t = useT()
  const id = useId()
  const notify = useNotify()
  const { session, setUnauthenticated } = useSession()
  const users = useAdminLoad(listUsers)
  const user = users.data?.find((item) => item.address.toLowerCase() === address.toLowerCase()) ?? null
  const self = user !== null && session.status === 'authenticated' && session.userId === user.id
  const [confirming, setConfirming] = useState(false)
  // Signing out everywhere ends every session: the list starts afresh.
  const [round, setRound] = useState(0)

  async function signOutEverywhere() {
    if (user === null) return
    const startedAt = Date.now()
    await signOutUser(user.id)
    if (self) {
      setUnauthenticated()
      return
    }
    setRound((value) => value + 1)
    notify({ tone: 'success', text: t('admin.users.done'), startedAt })
  }

  return (
    <section className="flex flex-col gap-3" aria-labelledby={`${id}-title`}>
      <SectionHeading id={`${id}-title`} title={t('admin.users.sessions')}>
        {user !== null && (
          <Button type="button" variant="outline" size="sm" onClick={() => setConfirming(true)}>
            {t('admin.users.signOut')}
          </Button>
        )}
      </SectionHeading>
      {users.error !== null && <AdminLoadError error={users.error} fallback="admin.users.loadFailed" onRetry={users.reload} />}
      {users.data === null && users.error === null && <AdminListSkeleton rows={2} />}
      {users.data !== null && user === null && <EmptyLine>{t('admin.users.noSessions')}</EmptyLine>}
      {user !== null && <SessionList key={round} user={user} />}
      <ConfirmDialog
        open={confirming}
        title={t('admin.users.signOutTitle', { address })}
        body={self ? t('admin.users.signOutSelf') : undefined}
        confirm={t('admin.users.signOut')}
        failed="admin.users.actionFailed"
        onConfirm={signOutEverywhere}
        onClose={() => setConfirming(false)}
      />
    </section>
  )
}
