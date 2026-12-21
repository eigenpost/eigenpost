/**
 * What the server is for, asked in place of who can sign in: the answer sets the same rules the admin
 * app's Access page shows, where anything finer is set afterwards. It is the last step.
 */
import { useState } from 'react'
import { setupPurpose } from '@eigenpost/api'
import type { SetupPurpose, SetupResult } from '@eigenpost/api/types'
import { AnswerGroup } from '@eigenpost/ui/components/answer-group'
import { Button } from '@eigenpost/ui/components/button'
import { Notice } from '@eigenpost/ui/components/notice'
import { Spinner } from '@eigenpost/ui/components/spinner'
import { SetupActions, SetupShell } from '@/setup-shell'
import { setupErrorText } from '@/setup-errors'
import { useT } from '@/i18n'

export function PurposeStep({
  domain,
  interrupted,
  onDone,
}: {
  /** The administrator's domain, before someone else's mail server; `null` when the server has domains of its own. */
  domain: string | null
  interrupted: (err: unknown) => boolean
  onDone: (result: SetupResult) => void
}) {
  const t = useT()
  const [purpose, setPurpose] = useState<SetupPurpose>('own')
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)

  async function save() {
    setBusy(true)
    setError(null)
    try {
      onDone(await setupPurpose(purpose))
    } catch (err) {
      setBusy(false)
      if (!interrupted(err)) setError(setupErrorText(err, 'setup.purpose.failed'))
    }
  }

  return (
    <SetupShell screen="purpose" title={t('setup.step.purpose')}>
      {error !== null && <Notice tone="danger">{error}</Notice>}
      <AnswerGroup<SetupPurpose>
        question={t('setup.purpose.question')}
        value={purpose}
        disabled={busy}
        options={[
          domain === null
            ? { value: 'own', label: t('setup.purpose.organization'), detail: t('setup.purpose.organizationDetail') }
            : { value: 'own', label: t('setup.purpose.domain', { domain }), detail: t('setup.purpose.domainDetail', { domain }) },
          { value: 'anyone', label: t('setup.purpose.anyone'), detail: t('setup.purpose.anyoneDetail') },
        ]}
        onChoose={setPurpose}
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
