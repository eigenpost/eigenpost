/**
 * What a Google or Microsoft account can't do in the webmail, and why: its provider manages it, or
 * its mail server doesn't offer it.
 */
import { t } from '@/i18n'
import type { AccountFeatures, FieldOwner, SignInProvider } from '@eigenpost/api/types'

/** The provider an account signs in through, or null for a password account. */
export function accountProvider(account: { signIn?: string }): SignInProvider | null {
  return account.signIn === 'google' || account.signIn === 'microsoft' ? account.signIn : null
}

/** "Managed at Google": why a provider account can't change something here. */
export function managedAtText(provider: SignInProvider, translate: typeof t = t): string {
  return provider === 'google' ? translate('settings.managedAt.google') : translate('settings.managedAt.microsoft')
}

/** Whether a Google or Microsoft account's person still has to allow `feature` at the provider. */
export function needsAccess(account: { signIn?: string; features?: AccountFeatures }, feature: 'autoReply'): boolean {
  return accountProvider(account) !== null && account.features?.[feature] === false && account.features.reason === 'access'
}

/** "Set by Google": a field the account's provider decides itself. */
export function setByText(owner: FieldOwner, translate: typeof t = t): string {
  return owner === 'google' ? translate('settings.setBy.google') : translate('settings.setBy.microsoft')
}

/**
 * Why filters or auto-reply can't be set for this account here, or null when they can: managed at
 * the provider, or not offered by the account's mail server.
 */
export function featureOffText(
  account: { signIn?: string; features?: { filters: boolean; autoReply: boolean; reason?: string } },
  feature: 'filters' | 'autoReply',
  translate: typeof t = t,
): string | null {
  if (account.features?.[feature] !== false) return null
  const provider = accountProvider(account)
  if (provider !== null) return managedAtText(provider, translate)
  if (account.features.reason === 'server') return translate('settings.notOnServer')
  return null
}
