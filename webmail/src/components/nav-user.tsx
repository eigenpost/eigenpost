/**
 * `NavUser` is Eigenpost's account switcher: the trigger shows the open mailbox, and the menu
 * shows the open account first with a gear to its row in Settings → Accounts
 * (`/settings/accounts/:id`), then the three others opened last on this device, one click from
 * switching, then "More accounts" (to Settings, which lists them all) and "Add another account".
 * Switching is the menu's most common use, so it is never behind a submenu. A link to
 * `/settings` covers the rest (global two-factor authentication and — for administrators —
 * recovery).
 *
 * Eigenpost's `User` identity has no display name (data-model.md: `User.ID` is an
 * opaque UUID, "never derived from mailbox address") — there is no backend field to
 * show as a GitHub-style bold "name" over a muted email. `accountName` derives a
 * cosmetic, readable label from the mail account's address (`accountAddress`) local-part purely
 * for display (e.g. "alice.smith@example.com" -> "Alice Smith"); the real identity
 * shown and truncated with an ellipsis underneath is that address.
 *
 * Fetches its own account list (`useAccounts`) rather than receiving one via props —
 * the rest of the sidebar only needs the *active* account's id, but this menu
 * specifically needs every configured account to list them as switch targets.
 *
 * On touch the same entries expand in place above the user row instead: a dropdown with a
 * submenu is fiddly with a finger and covers the sidebar it came from, while a region in the
 * footer keeps every account one tap away at full width.
 *
 * New mail elsewhere: the button carries a dot while another account has unread mail in its Inbox,
 * and each other account carries its Inbox unread (a dot with unread counts off). The counts come
 * from the new-mail stream (`lib/account-unread.ts`); the open account's are in the sidebar.
 */
import { useContext, useEffect, useState, useSyncExternalStore, type CSSProperties, type ReactNode } from 'react'
import { useLocation, useNavigate } from 'react-router'
import {
  CalendarIcon,
  CheckIcon,
  ChevronsUpDownIcon,
  DownloadIcon,
  KeyboardIcon,
  LogOutIcon,
  SettingsIcon,
  UserPlusIcon,
  UsersIcon,
} from 'lucide-react'
import { AddAccountDialog } from '@/components/add-account-dialog'
import { Avatar, AvatarFallback } from '@eigenpost/ui/components/avatar'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@eigenpost/ui/components/collapsible'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@eigenpost/ui/components/dropdown-menu'
import { Separator } from '@eigenpost/ui/components/separator'
import {
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
  useSidebar,
} from '@eigenpost/ui/components/sidebar'
import { useAccountSwitch, useTabAccount } from '@/context/account-switch-context'
import { useShowShortcuts } from '@/context/shortcuts-context'
import { CalendarContext, useSheet } from '@/context/calendar-context'
import { useLayoutMode } from '@/hooks/use-layout-mode'
import { Unavailable, UnavailableMenuItem } from '@eigenpost/ui/components/unavailable'
import { RAIL_BUTTON, useIconRail } from '@/hooks/use-icon-rail'
import { useTouch } from '@eigenpost/ui/hooks/use-touch'
import { useAccounts } from '@/hooks/use-accounts'
import { usePreference } from '@/hooks/use-preference'
import { IS_MAC } from '@/hooks/use-global-shortcuts'
import { readAccountUnread, subscribeAccountUnread } from '@/lib/account-unread'
import { byRecentUse, markAccountUsed } from '@/lib/recent-accounts'
import { useSession } from '@/hooks/use-session'
import { useT } from '@/i18n'
import { accountName, formatInitials } from '@/lib/format-address'
import { runningStandalone, useInstallPrompt } from '@/lib/install-prompt'
import { accountAddress } from '@/lib/account-address'
import { cn } from '@eigenpost/ui/lib/utils'
import { logout } from '@/lib/api'
import { signOutDevice } from '@/lib/push'
import type { AccountListItem } from '@eigenpost/api/types'

/** How many other accounts the menu keeps one click away. */
const RECENT_ACCOUNTS = 3

export function NavUser() {
  const t = useT()
  const { isMobile, setOpen, setOpenMobile } = useSidebar()
  const iconOnly = useIconRail()
  const touch = useTouch()
  const { session, activeAccountId, setUnauthenticated } = useSession()
  const { requestAccountSwitch } = useAccountSwitch()
  const { data: accounts, refetch } = useAccounts()
  // Outside the mailbox (Settings opened directly) nothing else gives the tab its account.
  useTabAccount(accounts)
  const navigate = useNavigate()
  const showShortcuts = useShowShortcuts()
  const { canInstall, install } = useInstallPrompt()
  // Phones have no room for the header's Calendar button: the right sheet opens from here.
  const sheet = useSheet()
  const calendar = useContext(CalendarContext)
  const { pathname } = useLocation()
  const sheetHere = useLayoutMode() === 'phone' && sheet !== null && calendar !== null && pathname.startsWith('/mail/')
  const sheetReason = calendar?.unavailable ? t('calendar.sheet.unavailable') : undefined

  const [signingOut, setSigningOut] = useState(false)
  const [addOpen, setAddOpen] = useState(false)
  const [expanded, setExpanded] = useState(false)

  const activeAccount = accounts?.find((account) => account.id === activeAccountId) ?? null
  const otherAccounts = accounts?.filter((account) => account.id !== activeAccountId) ?? []
  const unread = useSyncExternalStore(subscribeAccountUnread, readAccountUnread)
  const showCounts = usePreference('unreadCounts')
  const shortcutsOn = usePreference('shortcuts')
  /** Its Ctrl/⌘ + digit, from its place in the accounts list; none past the ninth. */
  const keyFor = (id: string) => {
    const place = (accounts?.findIndex((account) => account.id === id) ?? -1) + 1
    return shortcutsOn && runningStandalone() && place >= 1 && place <= 9 ? `${IS_MAC ? '⌘' : 'Ctrl+'}${place}` : null
  }
  const unreadElsewhere = otherAccounts.some((account) => (unread[account.id] ?? 0) > 0)
  useEffect(() => {
    if (activeAccountId) markAccountUsed(activeAccountId)
  }, [activeAccountId])
  // Chosen by use, shown in the accounts list's order: rows (and their keys) don't move on each switch.
  const recentIds = new Set(byRecentUse(otherAccounts).slice(0, RECENT_ACCOUNTS).map((account) => account.id))
  const recentAccounts = otherAccounts.filter((account) => recentIds.has(account.id))
  const moreAccounts = otherAccounts.filter((account) => !recentIds.has(account.id))
  const moreLabel = (
    <>
      <span className="flex-1 truncate">{t('shell.navUser.moreAccounts')}</span>
      {moreAccounts.some((account) => (unread[account.id] ?? 0) > 0) && (
        <span role="img" aria-label={t('reading.conversationView.unread')} className="size-2 shrink-0 rounded-full bg-primary" />
      )}
      <span className="text-xs text-muted-foreground tabular-nums">{moreAccounts.length}</span>
    </>
  )
  // Falls back to the session's userId only for the brief window before the accounts
  // list resolves — every real render past that has a matching AccountListItem.
  const activeEmail = activeAccount
    ? accountAddress(activeAccount)
    : session.status === 'authenticated'
      ? session.userId
      : ''
  const activeName = accountName(activeEmail)
  const triggerLabel = unreadElsewhere ? t('shell.navUser.unreadElsewhere', { name: activeName }) : activeName
  const avatar = (
    // The menu button truncates its last span, which the avatar is in the collapsed rail; the round
    // clip would cut the unread dot on its corner down to a sliver.
    <Avatar className="overflow-visible!">
      <AccountFallback address={activeEmail} name={activeName} />
      {/* On the avatar's top-right corner, cut out from it by a ring in the rail's colour. */}
      {unreadElsewhere && (
        <span aria-hidden="true" className="absolute -end-0.5 -top-0.5 size-2.5 rounded-full bg-primary ring-2 ring-sidebar" />
      )}
    </Avatar>
  )

  async function handleSignOut() {
    setSigningOut(true)
    // First, while the session still lets the server drop this device; it never throws.
    await signOutDevice()
    try {
      await logout()
    } catch (err) {
      // Sign out locally regardless: a failed request must not leave mail reachable.
      // The screen unmounts on sign-out, so the failure is logged, not shown.
      console.warn('Sign-out request failed; signed out locally', err)
    } finally {
      setUnauthenticated()
      setSigningOut(false)
    }
  }

  const addAccountDialog = (
    <AddAccountDialog
      open={addOpen}
      onOpenChange={setAddOpen}
      onAdded={(account) => {
        refetch()
        requestAccountSwitch(account.id)
        // On a phone the sheet stayed open under the dialog; the new account's mail shows now.
        setOpenMobile(false)
      }}
    />
  )

  if (touch) {
    // The collapsed rail is too narrow for names, so opening the region widens the sidebar
    // first; the region stays shut while the rail is collapsed.
    const open = expanded && !iconOnly
    // Every entry leaves the region behind: it collapses, and on a phone the sidebar sheet
    // closes so the chosen screen shows.
    const leave = (action: () => void) => () => {
      setExpanded(false)
      setOpenMobile(false)
      action()
    }
    return (
      <SidebarMenu>
        <SidebarMenuItem>
          <Collapsible
            open={open}
            onOpenChange={(next) => {
              if (next && iconOnly) setOpen(true)
              setExpanded(next)
            }}
            className="flex flex-col"
          >
            <CollapsibleContent className="h-(--collapsible-panel-height) overflow-hidden transition-[height] duration-(--motion-base) ease-motion data-ending-style:h-0 data-starting-style:h-0">
              <div className="flex max-h-[50dvh] flex-col gap-1 overflow-y-auto overscroll-contain pb-2">
                {/* The other accounts only: the row below already names the one this is. */}
                {recentAccounts.length > 0 && (
                  <ul className="flex flex-col gap-1">
                    {recentAccounts.map((account) => (
                      <TouchAccountRow
                        key={account.id}
                        account={account}
                        current={false}
                        unread={<UnreadMark count={unread[account.id] ?? 0} showCount={showCounts} />}
                        needsUpdateLabel={t('shell.navUser.needsUpdate')}
                        onSelect={leave(() => requestAccountSwitch(account.id))}
                      />
                    ))}
                  </ul>
                )}
                {moreAccounts.length > 0 && (
                  <SidebarMenuButton className="h-11" onClick={leave(() => navigate('/settings/accounts'))}>
                    <UsersIcon />
                    {moreLabel}
                  </SidebarMenuButton>
                )}
                {/* The dialog lives in the sidebar, so on a phone the sheet must stay open under
                    it: closing the sheet would unmount the dialog the moment it opens. */}
                <SidebarMenuButton
                  className="h-11"
                  onClick={() => {
                    setExpanded(false)
                    setAddOpen(true)
                  }}
                >
                  <UserPlusIcon />
                  <span>{t('shell.navUser.addAccount')}</span>
                </SidebarMenuButton>
                {sheetHere &&
                  (sheetReason !== undefined ? (
                    <Unavailable reason={sheetReason}>
                      <SidebarMenuButton className="h-11">
                        <CalendarIcon />
                        <span>{t('calendar.sheet.calendar')}</span>
                      </SidebarMenuButton>
                    </Unavailable>
                  ) : (
                    <SidebarMenuButton className="h-11" onClick={leave(() => sheet?.setOpen(true))}>
                      <CalendarIcon />
                      <span>{t('calendar.sheet.calendar')}</span>
                    </SidebarMenuButton>
                  ))}
                <SidebarMenuButton className="h-11" onClick={leave(() => navigate('/settings'))}>
                  <SettingsIcon />
                  <span>{t('shell.navUser.settings')}</span>
                </SidebarMenuButton>
                {canInstall && (
                  <SidebarMenuButton className="h-11" onClick={leave(install)}>
                    <DownloadIcon />
                    <span>{t('shell.navUser.installApp')}</span>
                  </SidebarMenuButton>
                )}
                <Separator className="my-1" />
                <SidebarMenuButton className="h-11" onClick={handleSignOut} disabled={signingOut}>
                  <LogOutIcon className="rtl:-scale-x-100" />
                  <span>{signingOut ? t('shell.navUser.signingOut') : t('shell.navUser.signOut')}</span>
                </SidebarMenuButton>
              </div>
            </CollapsibleContent>
            <CollapsibleTrigger
              render={
                <SidebarMenuButton
                  aria-label={triggerLabel}
                  className={cn(
                    RAIL_BUTTON,
                    'px-0.5 data-panel-open:bg-sidebar-accent data-panel-open:text-sidebar-accent-foreground pointer-coarse:h-14',
                  )}
                />
              }
            >
              {avatar}
              {/* Name and address, like the desktop menu's card: the row says whose mail this is. */}
              {!iconOnly && (
                <span className="grid min-w-0 flex-1 text-start leading-tight">
                  <span className="truncate font-medium">{activeName}</span>
                  <span className="truncate text-xs text-muted-foreground">{activeEmail}</span>
                </span>
              )}
              {/* Up and down: it opens in place above the row and closes back into it. */}
              {!iconOnly && <ChevronsUpDownIcon className="me-1.5 shrink-0 text-muted-foreground" />}
            </CollapsibleTrigger>
          </Collapsible>
        </SidebarMenuItem>
        {addAccountDialog}
      </SidebarMenu>
    )
  }

  return (
    <SidebarMenu>
      <SidebarMenuItem>
        <DropdownMenu>
          <DropdownMenuTrigger
            render={
              <SidebarMenuButton
                aria-label={triggerLabel}
                tooltip={{ children: activeName, hidden: !iconOnly }}
                className={cn(
                  RAIL_BUTTON,
                  'px-0.5 data-open:bg-sidebar-accent data-open:text-sidebar-accent-foreground',
                )}
              />
            }
          >
            {avatar}
            {!iconOnly && <span>{activeName}</span>}
          </DropdownMenuTrigger>
          <DropdownMenuContent
            className="w-72 rounded-lg p-2"
            side={isMobile ? 'bottom' : 'inline-end'}
            align="end"
            sideOffset={4}
          >
            {/* The open account, marked, with its settings one click away. */}
            <div aria-current="true" className="flex items-center gap-1 p-1 ps-2">
              <Avatar>
                <AccountFallback address={activeEmail} name={activeName} />
              </Avatar>
              <div className="grid min-w-0 flex-1 gap-0.5 ps-1.5 text-start">
                <span className="truncate text-sm font-semibold">{activeName}</span>
                <span className="truncate text-xs text-muted-foreground">{activeEmail}</span>
              </div>
              {activeAccountId && keyFor(activeAccountId) !== null && (
                <kbd className="shrink-0 font-sans text-xs text-muted-foreground tabular-nums">{keyFor(activeAccountId)}</kbd>
              )}
              <DropdownMenuItem
                aria-label={t('shell.navUser.accountSettings')}
                title={t('shell.navUser.accountSettings')}
                onClick={() => activeAccountId && navigate(`/settings/accounts/${encodeURIComponent(activeAccountId)}`)}
                disabled={!activeAccountId}
                className="size-8 shrink-0 justify-center p-0"
              >
                <SettingsIcon />
              </DropdownMenuItem>
            </div>

            {/* The others opened last, one click from switching; Settings lists the rest. */}
            {recentAccounts.length > 0 && <DropdownMenuSeparator />}
            {recentAccounts.length > 0 && (
              <div>
                {recentAccounts.map((account) => (
                  <DropdownMenuItem
                    key={account.id}
                    onClick={() => requestAccountSwitch(account.id)}
                    className="gap-2.5 py-1.5"
                  >
                    <AccountIdentity
                      account={account}
                      unread={<UnreadMark count={unread[account.id] ?? 0} showCount={showCounts} />}
                      needsUpdateLabel={t('shell.navUser.needsUpdate')}
                    />
                    {keyFor(account.id) !== null && (
                      <kbd className="shrink-0 font-sans text-xs text-muted-foreground tabular-nums">{keyFor(account.id)}</kbd>
                    )}
                  </DropdownMenuItem>
                ))}
              </div>
            )}
            {moreAccounts.length > 0 && (
              <DropdownMenuItem onClick={() => navigate('/settings/accounts')} className="mt-1">
                <UsersIcon />
                {moreLabel}
              </DropdownMenuItem>
            )}
            <DropdownMenuItem onClick={() => setAddOpen(true)} className="mt-1">
              <UserPlusIcon />
              {t('shell.navUser.addAccount')}
            </DropdownMenuItem>

            <DropdownMenuSeparator />
            {sheetHere &&
              (sheetReason !== undefined ? (
                <UnavailableMenuItem reason={sheetReason} icon={<CalendarIcon />}>
                  {t('calendar.sheet.calendar')}
                </UnavailableMenuItem>
              ) : (
                <DropdownMenuItem
                  onClick={() => {
                    setOpenMobile(false)
                    sheet?.setOpen(true)
                  }}
                >
                  <CalendarIcon />
                  {t('calendar.sheet.calendar')}
                </DropdownMenuItem>
              ))}
            <DropdownMenuItem onClick={() => navigate('/settings')}>
              <SettingsIcon />
              {t('shell.navUser.settings')}
            </DropdownMenuItem>
            {showShortcuts && (
              <DropdownMenuItem onClick={showShortcuts}>
                <KeyboardIcon />
                {t('shell.navUser.shortcuts')}
              </DropdownMenuItem>
            )}
            {canInstall && (
              <DropdownMenuItem onClick={install}>
                <DownloadIcon />
                {t('shell.navUser.installApp')}
              </DropdownMenuItem>
            )}
            <DropdownMenuSeparator />
            <DropdownMenuItem onClick={handleSignOut} disabled={signingOut}>
              <LogOutIcon className="rtl:-scale-x-100" />
              {signingOut ? t('shell.navUser.signingOut') : t('shell.navUser.signOut')}
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </SidebarMenuItem>

      {addAccountDialog}
    </SidebarMenu>
  )
}

/** One account in the touch region: a full-width 56 px row. The current account is marked
 * and opens its settings; any other switches to it. */
function TouchAccountRow({
  account,
  current,
  unread,
  needsUpdateLabel,
  onSelect,
}: {
  account: AccountListItem
  current: boolean
  unread: ReactNode
  needsUpdateLabel: string
  onSelect: () => void
}) {
  return (
    <li>
      <SidebarMenuButton
        aria-current={current ? 'true' : undefined}
        onClick={onSelect}
        className="h-14 gap-2.5 px-2"
      >
        <AccountIdentity account={account} unread={unread} needsUpdateLabel={needsUpdateLabel} />
        {current && <CheckIcon className="text-foreground" />}
      </SidebarMenuButton>
    </li>
  )
}

/** An account as both menus show it: avatar, name over address, its Inbox unread, and a note when
 * its sign-in needs updating. */
function AccountIdentity({
  account,
  unread,
  needsUpdateLabel,
}: {
  account: AccountListItem
  unread: ReactNode
  needsUpdateLabel: string
}) {
  const email = accountAddress(account)
  const name = accountName(email)
  return (
    <>
      <Avatar>
        <AccountFallback address={email} name={name} />
      </Avatar>
      <div className="grid min-w-0 flex-1 gap-0.5 text-start">
        <span className="truncate text-sm font-semibold">{name}</span>
        <span className="truncate text-xs text-muted-foreground">{email}</span>
      </div>
      {unread}
      {account.credentialStatus === 'needs_update' && (
        <span className="shrink-0 rounded bg-amber-500/10 px-1.5 py-0.5 text-xs whitespace-nowrap text-amber-700 dark:text-amber-400">
          {needsUpdateLabel}
        </span>
      )}
    </>
  )
}

/** An account's Inbox unread in the menu: the count in a bubble, like the rail's folders (99+ past
 * 99), or a dot with unread counts off. Nothing at none. */
function UnreadMark({ count, showCount }: { count: number; showCount: boolean }) {
  const t = useT()
  if (count <= 0) return null
  if (!showCount) {
    return <span role="img" aria-label={t('reading.conversationView.unread')} className="size-2 shrink-0 rounded-full bg-primary" />
  }
  return (
    <span className="flex h-5 min-w-5 shrink-0 items-center justify-center rounded-full bg-muted px-1.5 text-xs font-semibold tabular-nums text-foreground">
      {count > 99 ? '99+' : count}
    </span>
  )
}

/** An account's initials on a tint of its own, the same on every device, so accounts tell apart at a
 * glance. The hue comes from the address; lightness and chroma are fixed, so the initials keep their
 * contrast in both themes. */
function AccountFallback({ address, name }: { address: string; name: string }) {
  let hue = 0
  for (const char of address.toLowerCase()) hue = (hue * 31 + char.charCodeAt(0)) % 360
  return (
    <AvatarFallback
      style={{ '--account-hue': hue } as CSSProperties}
      className="bg-[oklch(0.9_0.05_var(--account-hue))] text-[oklch(0.3_0.06_var(--account-hue))] dark:bg-[oklch(0.38_0.07_var(--account-hue))] dark:text-[oklch(0.95_0.03_var(--account-hue))]"
    >
      {formatInitials(name)}
    </AvatarFallback>
  )
}
