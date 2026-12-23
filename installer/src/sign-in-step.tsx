/**
 * Who can sign in, the last step: the answer sets the same rules the admin app's Access page shows, where
 * anything finer is set afterwards.
 */
import { useState } from 'react'
import { setupSignIn } from '@eigenpost/api'
import type { SetupResult, SetupSignIn } from '@eigenpost/api/types'
import { AnswerGroup } from '@eigenpost/ui/components/answer-group'
import { Button } from '@eigenpost/ui/components/button'
import { Notice } from '@eigenpost/ui/components/notice'
import { Spinner } from '@eigenpost/ui/components/spinner'
import { SetupActions, SetupShell } from '@/setup-shell'
import { setupErrorText } from '@/setup-errors'
import { useT } from '@/i18n'

export function SignInStep({
  domain,
  initialError,
  interrupted,
  onDone,
}: {
  /** The administrator's domain, before someone else's mail server; `null` when the server has domains of its own. */
  domain: string | null
  /** Why the answer the link carried was refused. */
  initialError: string | null
  interrupted: (err: unknown) => boolean
  onDone: (result: SetupResult) => void
}) {
  const t = useT()
  const [who, setWho] = useState<SetupSignIn>('domains')
  const [error, setError] = useState<string | null>(initialError)
  const [busy, setBusy] = useState(false)

  async function save() {
    setBusy(true)
    setError(null)
    try {
      onDone(await setupSignIn(who))
    } catch (err) {
      setBusy(false)
      if (!interrupted(err)) setError(setupErrorText(err, 'setup.signIn.failed'))
    }
  }

  return (
    <SetupShell screen="signIn" title={t('setup.step.signIn')}>
      {error !== null && <Notice tone="danger">{error}</Notice>}
      <AnswerGroup<SetupSignIn>
        question={t('setup.signIn.question')}
        value={who}
        disabled={busy}
        options={[
          { value: 'domains', label: domain === null ? t('setup.signIn.domains') : t('setup.signIn.domain', { domain }) },
          { value: 'anyone', label: t('setup.signIn.anyone'), detail: t('setup.signIn.anyoneDetail') },
        ]}
        onChoose={setWho}
      />
      <SetupActions>
        <Button type="button" disabled={busy} onClick={() => void save()}>
          {busy && <Spinner data-icon="inline-start" />}
          {busy ? t('setup.saving') : t('setup.continue')}
        </Button>
      </SetupActions>
    </SetupShell>
  )
}
