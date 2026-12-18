/**
 * An account's Filters (Settings → the account → Filters): its server-side filter scripts
 * (`FiltersPanel`), or on a Google or Microsoft account the provider's own filters. Until the person
 * allows access there, Allow access stands in for the list. On an account whose mail server has
 * none, New filter shows disabled with that reason, and its server is never asked.
 */
import { PlusIcon } from 'lucide-react'
import { AllowAccess } from '@/components/auto-reply-settings-section'
import { FiltersPanel } from '@/components/filters-panel'
import { Unavailable } from '@eigenpost/ui/components/unavailable'
import { Button } from '@eigenpost/ui/components/button'
import type { AccountListItem } from '@eigenpost/api/types'
import { featureOffText, needsAccess } from '@/lib/provider-features'
import { useT } from '@/i18n'

export function FilterSettingsSection({ account }: { account: AccountListItem }) {
  const t = useT()
  const offReason = featureOffText(account, 'filters', t)

  if (needsAccess(account, 'filters')) {
    return (
      <div className="flex flex-col items-start gap-2">
        <p className="text-sm text-muted-foreground">{t('settings.providerAccess.needed')}</p>
        <AllowAccess accountId={account.id} feature="filters" />
      </div>
    )
  }
  if (offReason !== null) {
    return (
      <div className="flex flex-col items-start gap-2">
        <Unavailable reason={offReason}>
          <Button type="button" variant="outline">
            <PlusIcon data-icon="inline-start" />
            {t('settings.filters.new')}
          </Button>
        </Unavailable>
        <p aria-hidden="true" className="text-xs text-muted-foreground">
          {offReason}
        </p>
      </div>
    )
  }
  return <FiltersPanel key={account.id} accountId={account.id} />
}
