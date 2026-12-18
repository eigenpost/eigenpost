/**
 * Holds "Filter mail like this" for one account's mail screen: the rule form, opened over
 * the screen. Whether the account has filters is asked only when the form opens, so a mail
 * screen never sends a request (and never reports a connection problem) for a menu item.
 *
 * The form reads the rules afresh each time it opens and saves the new rule after them, so
 * a change made in Settings since the screen loaded is never overwritten. Block sender does the
 * same at once: it reads the rules, adds one sending the sender's mail to Trash unless one already
 * does, and offers Undo.
 */
import { useContext, useMemo, useState, type ReactNode } from 'react'
import { FilterRuleDialog } from '@/components/filter-rule-dialog'
import { useOfflineReason } from '@/context/connection-context'
import { FilterLikeThisContext, type FilterLikeThisValue } from '@/context/filter-like-this-context'
import { useFilters } from '@/hooks/use-filters'
import { usePreference } from '@/hooks/use-preference'
import { t as translate, useT } from '@/i18n'
import { ApiError, getFilters, putFilters } from '@/lib/api'
import type { Rule } from '@eigenpost/api/types'
import { NotifyContext } from '@eigenpost/ui/lib/notify'
import { blockRule, blocksSender, MAX_RULES, ruleFromMessage } from '@/lib/filter-rules'

/** Why a filter change failed, for the person. */
function describe(err: unknown, fallback: string): string {
  if (err instanceof ApiError) {
    if (err.code === 'sieve_not_configured' || err.code === 'sieve_unsupported' || err.code === 'unsupported_extension') {
      return translate('notices.unavailable.noFilters')
    }
    if (err.message) return err.message
  }
  return fallback
}

export function FilterLikeThisProvider({ accountId, children }: { accountId: string; children: ReactNode }) {
  const unavailableReason = useOfflineReason()
  // Read without the throwing hook, as the filters panel does: some screens render this outside the notice provider.
  const notify = useContext(NotifyContext)
  const undoSeconds = usePreference('undoSeconds')
  const [sender, setSender] = useState<string | null>(null)
  const value = useMemo<FilterLikeThisValue>(() => {
    async function undo(addresses: string[]) {
      const startedAt = Date.now()
      try {
        const current = await getFilters(accountId)
        await putFilters(accountId, current.rules.filter((rule) => !addresses.some((address) => blocksSender(rule, address))))
      } catch (err) {
        notify?.({ tone: 'danger', text: describe(err, translate('reading.block.undoFailed')), startedAt })
      }
    }
    async function block(all: string[]) {
      const startedAt = Date.now()
      const listed = (addresses: string[]) => new Intl.ListFormat(document.documentElement.lang || undefined).format(addresses)
      try {
        const current = await getFilters(accountId)
        const fresh = all.filter((address) => !current.rules.some((rule) => blocksSender(rule, address)))
        if (fresh.length === 0) {
          notify?.({ tone: 'neutral', text: translate('reading.block.already', { address: listed(all) }), startedAt })
          return
        }
        if (current.rules.length + fresh.length > MAX_RULES) {
          notify?.({ tone: 'danger', text: translate('settings.filters.error.tooManyRules'), startedAt })
          return
        }
        // One save for every sender, so a provider gets one change and Undo takes them all back.
        await putFilters(accountId, [...current.rules, ...fresh.map((address) => blockRule(address, current.unavailable))])
        notify?.({
          tone: 'success',
          text: translate('reading.block.done', { address: listed(fresh) }),
          startedAt,
          duration: undoSeconds * 1000,
          action: { label: translate('notices.undo'), onAction: () => void undo(fresh) },
        })
      } catch (err) {
        notify?.({ tone: 'danger', text: describe(err, translate('reading.block.failed', { address: listed(all) })), startedAt })
      }
    }
    return {
      unavailableReason,
      open: (from) => setSender(from.email),
      block: (senders) => void block([...new Set(senders.map((from) => from.email.trim().toLowerCase()).filter((email) => email !== ''))]),
    }
  }, [accountId, notify, undoSeconds, unavailableReason])

  return (
    <FilterLikeThisContext value={value}>
      {children}
      {sender !== null && <NewRuleDialog accountId={accountId} sender={sender} onClose={() => setSender(null)} />}
    </FilterLikeThisContext>
  )
}

/** Mounted only while open, so its rules are read when it opens. */
function NewRuleDialog({ accountId, sender, onClose }: { accountId: string; sender: string; onClose: () => void }) {
  const t = useT()
  const filters = useFilters(accountId)
  const limits = filters.data?.unavailable
  // Made again once the account's limits are known (Gmail can't match a whole address); the id
  // stays, so the form starts over only when the condition changed.
  const [rule] = useState(() => ruleFromMessage({ from: { email: sender } }))
  const initial = { ...rule, conditions: ruleFromMessage({ from: { email: sender } }, limits).conditions }

  async function save(next: Rule) {
    if (filters.status === 'not-configured' || filters.status === 'unsupported') {
      throw new ApiError({ status: 0, code: undefined, message: t('notices.unavailable.noFilters') })
    }
    const rules = filters.data?.rules
    if (filters.status !== 'ready' || rules === undefined) {
      throw new ApiError({
        status: 0,
        code: undefined,
        message: filters.error?.message || t('settings.filters.loadFailed'),
      })
    }
    if (rules.length >= MAX_RULES) {
      throw new ApiError({ status: 0, code: undefined, message: t('settings.filters.error.tooManyRules') })
    }
    await filters.save([...rules, next])
  }

  return (
    <FilterRuleDialog
      key={initial.conditions[0].op}
      accountId={accountId}
      open
      onOpenChange={(open) => {
        if (!open) onClose()
      }}
      initial={initial}
      isNew
      extensions={filters.data?.extensions ?? null}
      limits={limits}
      onSave={save}
    />
  )
}
