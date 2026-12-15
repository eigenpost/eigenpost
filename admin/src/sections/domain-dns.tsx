/** A domain's DNS tab: every record it needs with its state, Fix with a DNS provider connected, and the zone file. */
import { DomainRecords } from '@/sections/domain-health'
import { useDomainCheck } from '@/sections/domain-checks'
import { Page, PageHeader } from '@/sections/admin-shared'
import { useRouteDomain } from '@/domains-state'
import { useT } from '@/i18n'

export function DomainDnsSection() {
  const t = useT()
  const name = useRouteDomain() ?? ''
  // Without a provider each record is marked by how its area's check went.
  const { state } = useDomainCheck(name)
  return (
    <Page width="wide">
      <PageHeader title={t('admin.dns.page')} />
      <DomainRecords domain={name} checks={state.data?.checks ?? []} />
    </Page>
  )
}
