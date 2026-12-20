/**
 * `FolderSettingsSection` is an account's Folders page in Settings (Settings → the account →
 * Folders) — full folder management (create/rename/delete/show/hide), following the
 * exact list-with-actions-and-dialogs pattern `account-settings-section.tsx` already
 * established for this page: a header, loading skeletons, an error banner, a `<ul>` of
 * rows, an "Add X" button, and dialogs for the create/rename flows. A failed
 * subscribe/unsubscribe has no dialog to sit in, so it goes to the bottom message;
 * create/rename/delete failures stay in their dialogs.
 *
 * These controls were first put into the icon-only sidebar rail (`folder-list.tsx`) via a hover-revealed
 * per-folder context menu — that placement was rejected as too confusing for a rail
 * meant only for folder *selection*, and `folder-list.tsx` has been reverted back to
 * read-only. Management lives here instead: folder names as readable text, each row's
 * actions behind an always-visible menu button, not hidden behind hover, on the app's default shadcn tokens
 * (DESIGN.md) with the same visual density as the Accounts section beside it.
 *
 * Fetches its own live `useFolders(accountId)` rather than reaching into
 * `App.tsx`'s shared call: this settings route is a separate render tree from the
 * mailbox shell (`use-folders.ts`'s "one shared call" rationale is about the mailbox
 * shell's own siblings needing to observe each other's `refetch()`, not about every
 * consumer app-wide) — `account-settings-section.tsx` similarly makes its own
 * independent `useAccounts()` call rather than sharing the mailbox shell's.
 *
 * System folders: Inbox, Sent, Drafts, Trash, Junk and Archive (by
 * `folderRole`, plus the account's `specialFolders.trash`/`.archive`) can't be renamed or
 * deleted, so their rows don't offer those. Any other folder the backend still protects surfaces
 * its `409 protected_folder` rejection verbatim.
 *
 * The loading skeleton shows as many rows as the account had last time (this page load),
 * else a fixed six, so the rows don't jump when the list arrives.
 *
 * "Add folder" always creates a top-level folder (no parent picker): a second `Select`
 * for a rarely-used case would add a step to the common one, and this is a management
 * view a person visits occasionally, not a high-frequency action worth the extra
 * control. `useFolderActions.createFolder`'s `parent` argument still accepts a nested
 * parent, so a parent picker can be added here later without any hook/API change.
 *
 * Every folder, system ones included, shows its message count, and its menu offers the
 * same actions as its right-click: "Delete all…" ("Empty…" in Trash and Spam) among them,
 * disabled while it holds no messages; it opens `DeleteAllDialog`.
 *
 * Rows show `folderDisplayName` ("INBOX" → "Inbox"); the server name stays the key, the
 * row's `title` and the rename field's starting value, since rename takes a server name.
 *
 * Folders are in two groups, shown in the sidebar and hidden (IMAP's `\Subscribed`, RFC 5258).
 * Dragging a folder sets its place, and one of the person's own its group too; its menu has Hide, Show and Move
 * up and down for a finger and the keyboard. Servers without LIST-EXTENDED (e.g. the dev
 * Greenmail) never report subscription; the folders reply then says `subscriptionKnown: false`
 * and there is one group, since every folder would wrongly read as hidden.
 */
import { Fragment, useEffect, useRef, useState, type DragEvent } from 'react'
import { GripVerticalIcon, MoreHorizontalIcon } from 'lucide-react'
import { Button } from '@eigenpost/ui/components/button'
import { FolderIcon } from '@/components/folder-icon'
import { ActionMenu, type MenuAction } from '@/components/action-menu'
import { ActionSheet } from '@/components/action-sheet'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger,
} from '@eigenpost/ui/components/dropdown-menu'
import { folderLabel, folderMenuGroups, useFolderDialogs } from '@/components/folder-dialogs'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { cn } from '@eigenpost/ui/lib/utils'
import { useNotify } from '@eigenpost/ui/lib/notify'
import { useFolderActions } from '@/hooks/use-folder-actions'
import { useFolders } from '@/hooks/use-folders'
import { useMarkAllRead } from '@/hooks/use-mark-all-read'
import { ApiError } from '@/lib/api'
import type { Folder } from '@eigenpost/api/types'
import { carries, FOLDER_DRAG_TYPE } from '@/lib/drag'
import { whileDragging } from '@/lib/drag-cancel'
import { isSystemFolder, SUBSCRIBED_ATTRIBUTE } from '@/lib/folder-role'
import { formatMessages } from '@/lib/format-count'
import { useTouch } from '@eigenpost/ui/hooks/use-touch'
import { ROWS, SettingsGroup, SettingsPage } from '@/components/settings/rows'
import { useT } from '@/i18n'

/** Where a dragged folder would land: beside another one, or just in the group. */
interface Landing {
  shown: boolean
  beside?: { name: string; edge: 'before' | 'after' }
}

/** Rows each account's list had when last shown, for the skeleton. */
const lastFolderCount = new Map<string, number>()

const DEFAULT_SKELETON_ROWS = 6
// Folder names' lengths, varied so the loading rows read as names.
const FOLDER_WIDTHS = ['w-1/4', 'w-1/3', 'w-1/5', 'w-2/5', 'w-1/4', 'w-1/3']

/** Frames its own page so New folder… sits beside the page's title, where every page keeps its add button. */
export function FolderSettingsSection({ accountId, title, description }: { accountId: string; title: string; description?: string }) {
  const t = useT()
  const {
    data: folders,
    specialFolders,
    subscriptionKnown,
    error,
    loading,
    refetch,
  } = useFolders(accountId)
  const actions = useFolderActions(accountId, refetch)
  const markAllRead = useMarkAllRead({ accountId, onChanged: refetch })
  useEffect(() => {
    if (folders && accountId) lastFolderCount.set(accountId, folders.length)
  }, [folders, accountId])
  const skeletonRows = lastFolderCount.get(accountId) || DEFAULT_SKELETON_ROWS
  const notify = useNotify()
  const addFolderRef = useRef<HTMLButtonElement>(null)

  const dialogs = useFolderDialogs({
    accountId,
    folders,
    specialFolders,
    actions,
    refetch,
    focusAfterDeleted: addFolderRef,
  })

  // A folder changes group at once; `at` is the list it did so in, so the next one takes over.
  const [switched, setSwitched] = useState<{ at: Folder[]; name: string; shown: boolean } | null>(null)
  const isShown = (folder: Folder) =>
    switched !== null && switched.at === folders && switched.name === folder.name
      ? switched.shown
      : !subscriptionKnown || isSystemFolder(folder, specialFolders) || folder.attributes.includes(SUBSCRIBED_ATTRIBUTE)

  async function setShown(name: string, shown: boolean) {
    const startedAt = Date.now()
    if (folders) setSwitched({ at: folders, name, shown })
    const outcome = await (shown ? actions.subscribeFolder(name) : actions.unsubscribeFolder(name))
    if (outcome.ok) return
    setSwitched(null)
    const { error: err } = outcome
    notify({
      tone: 'danger',
      text: err instanceof ApiError && err.message ? err.message : t('settings.shared.somethingWrong'),
      startedAt,
    })
  }

  const touch = useTouch()
  const { order } = dialogs
  const [dragged, setDragged] = useState<string | null>(null)
  const [landing, setLanding] = useState<Landing | null>(null)
  const stopDrag = useRef<(() => void) | null>(null)
  const endDrag = () => {
    stopDrag.current?.()
    stopDrag.current = null
    setDragged(null)
    setLanding(null)
  }
  useEffect(() => () => stopDrag.current?.(), [])

  function landingOf(event: DragEvent<HTMLElement>, shown: boolean): Landing | null {
    const moving = folders?.find((folder) => folder.name === dragged)
    if (!moving || !carries(event, FOLDER_DRAG_TYPE)) return null
    if (!shown && isSystemFolder(moving, specialFolders)) return null
    const row = (event.target as Element).closest<HTMLElement>('[data-place]')
    const name = row?.dataset.place
    if (row && name !== undefined && name !== dragged) {
      const box = row.getBoundingClientRect()
      return { shown, beside: { name, edge: event.clientY < box.top + box.height / 2 ? 'before' : 'after' } }
    }
    return isShown(moving) === shown ? null : { shown }
  }

  function over(event: DragEvent<HTMLElement>, shown: boolean) {
    const to = landingOf(event, shown)
    if (to) {
      event.preventDefault()
      event.dataTransfer.dropEffect = 'move'
    }
    if (JSON.stringify(to) !== JSON.stringify(landing)) setLanding(to)
  }

  function drop(event: DragEvent<HTMLElement>, shown: boolean) {
    const to = landingOf(event, shown)
    const moving = folders?.find((folder) => folder.name === dragged)
    endDrag()
    if (!to || !moving) return
    event.preventDefault()
    if (to.beside) {
      const { name, edge } = to.beside
      order.move(moving.name, edge === 'before' ? name : (order.names[order.names.indexOf(name) + 1] ?? null))
    }
    if (isShown(moving) !== shown) void setShown(moving.name, shown)
  }

  function group(shown: boolean) {
    const listed = (folders ?? []).filter((folder) => isShown(folder) === shown)
    const here = landing?.shown === shown ? landing : null
    return (
      // The heading and the space under the last row take a drop too: near the window's edge the
      // page scrolls under the pointer.
      <div
        className={cn(!shown && 'pb-12')}
        // Entering counts too: a quick drop can come before the first dragover.
        onDragEnter={(event) => over(event, shown)}
        onDragOver={(event) => over(event, shown)}
        onDragLeave={(event) => {
          if (event.currentTarget.contains(event.relatedTarget as Node | null)) return
          // The group entered next has already said where the folder lands.
          setLanding((current) => (current?.shown === shown ? null : current))
        }}
        onDrop={(event) => drop(event, shown)}
      >
        <SettingsGroup title={subscriptionKnown ? t(shown ? 'settings.folders.shown' : 'settings.folders.hidden') : undefined}>
          <ul className={cn('flex flex-col divide-y rounded-xl', here && !here.beside && 'ring-2 ring-primary')}>
            {listed.map((folder) => {
              const label = folderLabel(folder)
              const movable = order.names.includes(folder.name)
              const draggable = movable && !touch
              const edge = here?.beside?.name === folder.name ? here.beside.edge : null
              const pending = actions.state.status === 'pending' && actions.state.folder === folder.name
              const groups = folderMenuGroups(
                folder,
                specialFolders,
                { ...dialogs, setSubscribed: (target, next) => void setShown(target.name, next) },
                pending,
                { markAllRead: (target) => void markAllRead(target), subscriptionKnown },
              )
              return (
                <ActionMenu key={folder.name} groups={groups}>
                  <li
                    data-place={movable ? folder.name : undefined}
                    draggable={draggable}
                    onDragStart={(event) => {
                      if (!draggable) return
                      setDragged(folder.name)
                      // dragend can be swallowed; this gives the drag other ways to end.
                      stopDrag.current = whileDragging(endDrag, { native: true })
                      event.dataTransfer.effectAllowed = 'move'
                      event.dataTransfer.setData(FOLDER_DRAG_TYPE, folder.name)
                    }}
                    onDragEnd={endDrag}
                    className={cn(
                      'relative flex min-h-14 items-center gap-x-3 px-4 py-2.5 text-sm transition-colors first:rounded-t-xl last:rounded-b-xl hover:bg-muted/40',
                      draggable && 'cursor-grab',
                      dragged === folder.name && 'opacity-50',
                    )}
                  >
                    {edge && (
                      <span
                        aria-hidden="true"
                        className={cn('pointer-events-none absolute inset-x-1 z-10 h-0.5 rounded-full bg-primary', edge === 'before' ? '-top-px' : '-bottom-px')}
                      />
                    )}
                    {!touch && <GripVerticalIcon aria-hidden="true" className={cn('-mx-1 size-4 shrink-0 text-muted-foreground', !draggable && 'invisible')} />}
                    <span className="flex min-w-0 flex-1 items-center gap-2.5 [&_svg]:size-4 [&_svg]:shrink-0 [&_svg]:text-muted-foreground">
                      <FolderIcon accountId={accountId} folder={folder} />
                      <span className="min-w-0 truncate" title={folder.name}>
                        {label}
                      </span>
                    </span>
                    <span className="shrink-0 text-end text-xs whitespace-nowrap text-muted-foreground tabular-nums">{formatMessages(folder.exists)}</span>
                    <FolderRowMenu label={label} groups={groups} />
                  </li>
                </ActionMenu>
              )
            })}
            {listed.length === 0 && (
              <li className="flex min-h-14 items-center px-4 text-sm text-muted-foreground">
                {t(shown ? 'settings.folders.none' : 'settings.folders.noneHidden')}
              </li>
            )}
          </ul>
        </SettingsGroup>
      </div>
    )
  }

  return (
    <SettingsPage
      title={title}
      description={description}
      actions={
        <Button ref={addFolderRef} type="button" variant="outline" size="sm" onClick={dialogs.create} className="pointer-coarse:h-11">
          {t('settings.folders.new')}
        </Button>
      }
    >
      {accountId && (
        <>
          {loading && (
            <div className={cn(ROWS, 'loading-in')} role="status">
              <span className="sr-only">{t('settings.folders.loading')}</span>
              {Array.from({ length: skeletonRows }).map((_, i) => (
                <div key={i} className="flex min-h-14 items-center px-4 py-2.5">
                  <Skeleton className={cn('h-3', FOLDER_WIDTHS[i % FOLDER_WIDTHS.length])} />
                </div>
              ))}
            </div>
          )}

          {error && !loading && (
            <div role="alert" className="rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
              {error.message}
            </div>
          )}

          {folders && !loading && (
            <>
              {group(true)}
              {subscriptionKnown && group(false)}
            </>
          )}
        </>
      )}

      {dialogs.dialogs}
    </SettingsPage>
  )
}

/** A row's actions behind one button, so Delete all never stands alone as the row's only
 * visible control: a sheet for a finger, a dropdown for a mouse. */
function FolderRowMenu({ label, groups }: { label: string; groups: MenuAction[][] }) {
  const t = useT()
  const touch = useTouch()
  const [sheetOpen, setSheetOpen] = useState(false)
  const shown = groups.filter((group) => group.length > 0)
  const name = t('shell.folderList.moreActions', { folder: label })
  if (touch) {
    return (
      <>
        <Button
          type="button"
          variant="ghost"
          size="icon"
          aria-label={name}
          aria-haspopup="dialog"
          className="shrink-0 text-muted-foreground"
          onClick={() => setSheetOpen(true)}
        >
          <MoreHorizontalIcon />
        </Button>
        <ActionSheet open={sheetOpen} onOpenChange={setSheetOpen} groups={shown} title={label} />
      </>
    )
  }
  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        render={
          <Button type="button" variant="ghost" size="icon" aria-label={name} className="shrink-0 text-muted-foreground">
            <MoreHorizontalIcon />
          </Button>
        }
      />
      <DropdownMenuContent align="end" className="w-auto">
        {shown.map((group, index) => (
          <Fragment key={group[0].id}>
            {index > 0 && <DropdownMenuSeparator />}
            {group.map((action) =>
              action.submenu ? (
                <DropdownMenuSub key={action.id}>
                  <DropdownMenuSubTrigger disabled={action.disabled}>
                    {action.icon}
                    {action.label}
                  </DropdownMenuSubTrigger>
                  <DropdownMenuSubContent className="max-h-80">
                    {action.submenu.map((entry) => (
                      <DropdownMenuItem key={entry.id} onClick={entry.run}>
                        {entry.icon}
                        {entry.label}
                      </DropdownMenuItem>
                    ))}
                  </DropdownMenuSubContent>
                </DropdownMenuSub>
              ) : (
                <DropdownMenuItem
                  key={action.id}
                  disabled={action.disabled}
                  variant={action.destructive ? 'destructive' : 'default'}
                  onClick={action.run}
                >
                  {action.icon}
                  {action.label}
                </DropdownMenuItem>
              ),
            )}
          </Fragment>
        ))}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
