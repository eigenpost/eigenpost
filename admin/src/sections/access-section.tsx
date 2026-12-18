/**
 * The admin app's sign-in defaults: who can sign in (Sign-in rules), what accounts can be added (Accounts people can
 * add) and the human check on sign-in, each a page of its own. Without a part, the three on one page.
 */
import { useState } from 'react'
import { getSettings } from '@eigenpost/api'
import type { AccessSetting, HumanCheckSetting, Setting } from '@eigenpost/api/types'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { AdminLoadError, Page, PageHeader } from '@/sections/admin-shared'
import { AccessLead, AccessCard, type AccessPart } from '@/sections/access-card'
import { HumanCheckCard } from '@/sections/access-human-check'
import { SetDifferentlyOn } from '@/sections/page-parts'
import { useAdminLoad } from '@/use-admin'
import { useT, type TranslationKey } from '@/i18n'

const TITLES: Record<AccessPart | 'all' | 'humanCheck', TranslationKey> = {
  all: 'admin.section.access',
  signIn: 'admin.page.signInRules',
  addAccount: 'admin.page.addAccounts',
  humanCheck: 'admin.humanCheck.title',
}

export const SignInRulesSection = () => <AccessSection part="signIn" />
export const AddAccountsSection = () => <AccessSection part="addAccount" />
export const HumanCheckSection = () => <AccessSection part="humanCheck" />

export function AccessSection({ part }: { part?: AccessPart | 'humanCheck' }) {
  const t = useT()
  const { data, error, reload } = useAdminLoad(getSettings)
  // A save answers the setting as it now stands.
  const [saved, setSaved] = useState<Setting<AccessSetting> | null>(null)
  const access = saved ?? data?.access ?? null
  const [humanCheckSaved, setHumanCheckSaved] = useState<Setting<HumanCheckSetting> | null>(null)
  const humanCheck = humanCheckSaved ?? data?.humanCheck ?? null
  // The domains whose own list of what can be added replaces this one.
  const overridden = (access?.value.domains ?? []).filter((entry) => entry.add !== null).map((entry) => entry.domain)

  return (
    <Page width="form">
      <PageHeader title={t(TITLES[part ?? 'all'])} lead={part === 'humanCheck' ? t('admin.humanCheck.description') : <AccessLead />} />

      {error !== null && <AdminLoadError error={error} fallback="admin.settings.loadFailed" onRetry={reload} />}

      {data === null && error === null && (
        <div role="status">
          <span className="sr-only">{t('admin.loading')}</span>
          <Skeleton className="h-96 w-full rounded-xl" />
        </div>
      )}

      {part === 'addAccount' && <SetDifferentlyOn domains={overridden} page="add-accounts" />}
      {part !== 'humanCheck' && access !== null && <AccessCard setting={access} part={part} onSaved={setSaved} />}
      {(part === undefined || part === 'humanCheck') && humanCheck !== null && <HumanCheckCard setting={humanCheck} onSaved={setHumanCheckSaved} />}
    </Page>
  )
}
