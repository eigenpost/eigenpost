/**
 * A domain's Overview, the page it opens on: how it stands, how many mailboxes it has, its brand and its web
 * address in one band, each fact a link to the page that deals with it; then what needs attention for this
 * domain alone. Suspend and Delete are in the header's ⋯, as in the domain list.
 */
import { useState } from 'react'
import { useNavigate } from 'react-router'
import { CircleCheckIcon } from 'lucide-react'
import { getOverview, listBrands, setDomainDisabled } from '@eigenpost/api'
import { DropdownMenuItem, DropdownMenuSeparator } from '@eigenpost/ui/components/dropdown-menu'
import { useNotify } from '@eigenpost/ui/lib/notify'
import { Page, PageHeader, SectionHeading, StatusBadge } from '@/sections/admin-shared'
import { RowMenu, UnavailableItem } from '@/data-table'
import { StatusBand, StatusFact } from '@/sections/page-parts'
import { DomainDialogs, SuspendItem, type Pending } from '@/sections/domains-section'
import { WEBMAIL_SOURCE } from '@/access-domain'
import { domainStatus } from '@/sections/domain-checks'
import { AttentionRow, QuietLine } from '@/sections/overview-section'
import { concerns } from '@/attention'
import { domainPath, useDomains, useRouteDomain } from '@/domains-state'
import { useBundled } from '@/app-info-state'
import { adminErrorText, useAdminLoad } from '@/use-admin'
import { formatCount } from '@eigenpost/i18n/format-number'
import { useT } from '@/i18n'
import { FRAME } from '@/frame'

export function DomainOverviewSection() {
  const t = useT()
  const notify = useNotify()
  const navigate = useNavigate()
  const name = useRouteDomain() ?? ''
  const bundled = useBundled()
  const domains = useDomains()
  const brands = useAdminLoad(listBrands)
  const overview = useAdminLoad(bundled === true ? getOverview : null)
  const [pending, setPending] = useState<Pending>(null)
  const domain = domains.data?.find((item) => item.domain === name)
  const status = domain === undefined || bundled !== true ? null : domainStatus(domain, t)
  const brand = brands.data?.find((item) => item.domains.includes(name))
  const rows = concerns((overview.data?.attention ?? []).filter((item) => item.target === name), [], domains.data, t)

  async function turnOn() {
    const startedAt = Date.now()
    try {
      await setDomainDisabled(name, false)
      domains.reload()
    } catch (err) {
      notify({ tone: 'danger', text: adminErrorText(err, 'admin.domains.updateFailed'), startedAt })
    }
  }

  return (
    <Page width="wide">
      <div className="flex flex-col gap-6">
        <PageHeader
          title={name}
          lead={t('admin.page.domainLead')}
          badges={
            <>
              {status !== null && <StatusBadge tone={status.tone}>{status.text}</StatusBadge>}
              {domain?.disabled === true && <StatusBadge tone="warning">{t('admin.domains.off')}</StatusBadge>}
            </>
          }
          tools={
            <RowMenu header label={t('admin.actionsFor', { name })}>
              {domain === undefined ? (
                <UnavailableItem reason={t('admin.loading')}>{t('admin.turnOffEllipsis')}</UnavailableItem>
              ) : (
                <SuspendItem domain={domain} bundled={bundled} onTurnOn={() => void turnOn()} onSuspend={() => setPending({ kind: 'turnOff', domain })} />
              )}
              <DropdownMenuSeparator />
              {domain === undefined ? (
                <UnavailableItem reason={t('admin.loading')}>{t('admin.deleteEllipsis')}</UnavailableItem>
              ) : domain.mailboxes > 0 ? (
                <UnavailableItem reason={t('admin.domains.hasMailboxes', { count: domain.mailboxes })}>{t('admin.deleteEllipsis')}</UnavailableItem>
              ) : (
                <DropdownMenuItem variant="destructive" onClick={() => setPending({ kind: 'delete', domain })}>
                  {t('admin.deleteEllipsis')}
                </DropdownMenuItem>
              )}
            </RowMenu>
          }
        />

        <StatusBand label={t('admin.page.domainFacts', { domain: name })}>
          <StatusFact
            label={t('admin.domains.status')}
            to={domainPath(name, 'health')}
            loading={domain === undefined && domains.error === null}
            value={status === null ? t('admin.bundledOnly') : <StatusBadge tone={status.tone}>{status.text}</StatusBadge>}
          />
          <StatusFact
            label={t('admin.section.mailboxes')}
            to={domainPath(name, 'mailboxes')}
            loading={domain === undefined && domains.error === null}
            value={bundled === true && domain !== undefined ? formatCount(domain.mailboxes) : null}
          />
          <StatusFact
            label={t('admin.page.brand')}
            to={domainPath(name, 'brand')}
            loading={brands.data === null && brands.error === null}
            value={brand?.name ?? t('admin.domains.brandDefault')}
          />
          <StatusFact
            label={t('admin.page.webAddress')}
            to={domainPath(name, 'web-address')}
            loading={domain === undefined && domains.error === null}
            value={domain?.webmail ? <span dir="ltr">{domain.webmail}</span> : t('admin.source.none')}
            detail={domain === undefined ? undefined : t(WEBMAIL_SOURCE[domain.webmailSource])}
          />
        </StatusBand>
      </div>

      <section aria-labelledby="domain-attention" className="flex flex-col gap-3">
        <SectionHeading id="domain-attention" title={t('admin.overview.attention')} count={rows.length > 0 ? formatCount(rows.length) : undefined} />
        {rows.length === 0 ? (
          <QuietLine icon={<CircleCheckIcon aria-hidden="true" className="size-4 shrink-0 text-success" />}>{t('admin.overview.allClear')}</QuietLine>
        ) : (
          <ul className={`${FRAME} flex flex-col divide-y`}>
            {rows.map((row) => (
              <AttentionRow key={row.key} row={row} />
            ))}
          </ul>
        )}
      </section>

      <DomainDialogs pending={pending} onClose={() => setPending(null)} onDeleted={() => void navigate('/domains', { replace: true })} />
    </Page>
  )
}
