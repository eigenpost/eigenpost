/** What the server is to run: the whole mail server, or the webmail in front of mail kept elsewhere. */
import { useState } from 'react'
import type { InstallAnswers } from '@eigenpost/api/types'
import { AnswerGroup } from '@eigenpost/ui/components/answer-group'
import { Button } from '@eigenpost/ui/components/button'
import { SetupActions, SetupShell } from '@/setup-shell'
import { useT } from '@/i18n'

type Kind = InstallAnswers['kind']

export function RunStep({ initial, portsTaken, onDone }: { initial: Kind | null; portsTaken: boolean; onDone: (kind: Kind) => void }) {
  const t = useT()
  const [kind, setKind] = useState<Kind>(portsTaken ? 'webmail' : (initial ?? 'mail'))
  return (
    <SetupShell screen="run" title={t('setup.step.run')}>
      <AnswerGroup<Kind>
        question={t('setup.run.question')}
        value={kind}
        options={[
          {
            value: 'mail',
            label: t('setup.run.mail'),
            detail: t('setup.run.mailDetail'),
            ...(portsTaken ? { unavailable: t('setup.run.portsTaken') } : {}),
          },
          { value: 'webmail', label: t('setup.run.webmail'), detail: t('setup.run.webmailDetail') },
        ]}
        onChoose={setKind}
      />
      <SetupActions>
        <Button type="button" onClick={() => onDone(kind)}>
          {t('setup.continue')}
        </Button>
      </SetupActions>
    </SetupShell>
  )
}
