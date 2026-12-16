/**
 * Saved searches: the Save button beside an open search, and the sidebar's list under the
 * folders. A saved search keeps the words, filters and scope (and the folder, for one folder);
 * a date preset stays a preset, so "Last 7 days" moves with the days. They live in the
 * person's preferences per account (`savedSearches:<id>`), so every device has them.
 */
import { useContext, useEffect, useId, useRef, useState, type DragEvent, type FormEvent, type MouseEvent } from 'react'
import { ArrowDownIcon, ArrowUpIcon, BookmarkPlusIcon, MoreHorizontalIcon, PencilIcon, SearchIcon, Trash2Icon } from 'lucide-react'
import type { SearchFilters, SearchScope } from '@eigenpost/api/types'
import { Button } from '@eigenpost/ui/components/button'
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@eigenpost/ui/components/dialog'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { SidebarGroup, SidebarGroupContent, SidebarGroupLabel, SidebarMenu, SidebarMenuButton, SidebarMenuItem } from '@eigenpost/ui/components/sidebar'
import { UnavailableIf } from '@eigenpost/ui/components/unavailable'
import { useTouch } from '@eigenpost/ui/hooks/use-touch'
import { useNotify } from '@eigenpost/ui/lib/notify'
import { cn } from '@eigenpost/ui/lib/utils'
import { ActionMenu, type MenuAction } from '@/components/action-menu'
import { ActionSheet } from '@/components/action-sheet'
import { dateChoiceOf, patchFilters, presetRange } from '@/components/message-list/filter-values'
import { useOfflineReason } from '@/context/connection-context'
import { PreferencesContext } from '@/context/preferences-context'
import { RAIL_BUTTON, useIconRail } from '@/hooks/use-icon-rail'
import { usePreference } from '@/hooks/use-preference'
import { useT } from '@/i18n'
import { carries, SAVED_SEARCH_DRAG_TYPE } from '@/lib/drag'
import { whileDragging } from '@/lib/drag-cancel'
import { sameFolder } from '@/lib/folder-role'
import { withSearch, type MailSearch } from '@/lib/mail-route'
import {
  applyPatch,
  MAX_SAVED_SEARCH_NAME,
  MAX_SAVED_SEARCH_WORDS,
  MAX_SAVED_SEARCHES,
  preferencesFit,
  savedSearchesKey,
  savedSearchesOf,
  type SavedSearch,
} from '@/lib/preferences'

/** The open search as a saved search named `name`: a date that is still a preset's days is kept
 * as that preset. */
function toSaved(name: string, folder: string, query: string, scope: SearchScope, filters: SearchFilters | undefined): SavedSearch {
  const saved: SavedSearch = { name, scope }
  if (query !== '') saved.q = query
  if (scope === 'folder') saved.folder = folder
  const choice = dateChoiceOf(filters)
  let kept = filters
  if (choice === 'today' || choice === 'last7' || choice === 'last30') {
    saved.date = choice
    kept = patchFilters(filters, { since: '', until: '' })
  }
  if (kept) saved.filters = kept
  return saved
}

/** The search `saved` runs today: its preset turned into today's days. */
function searchOf(saved: SavedSearch): MailSearch {
  const filters = saved.date ? { ...saved.filters, ...presetRange(saved.date) } : saved.filters
  return filters ? { query: saved.q ?? '', scope: saved.scope, filters } : { query: saved.q ?? '', scope: saved.scope }
}

/** Without a `PreferencesProvider` there are none and nothing is saved. */
function useSavedSearches(accountId: string) {
  const preferences = useContext(PreferencesContext)
  return {
    list: preferences ? savedSearchesOf(preferences.preferences, accountId) : [],
    save: (next: SavedSearch[]) => preferences?.setSavedSearches(accountId, next),
    /** Whether `next` fits in the preferences document's cap. */
    fits: (next: SavedSearch[]) =>
      !preferences ||
      preferencesFit(preferences.preferences, applyPatch(preferences.preferences, { [savedSearchesKey(accountId)]: next })),
  }
}

/** Asks for a name: saving a search, or renaming a saved one. */
function NameDialog({
  open,
  title,
  initial,
  submitLabel,
  onClose,
  onSubmit,
}: {
  open: boolean
  title: string
  initial: string
  submitLabel: string
  onClose: () => void
  onSubmit: (name: string) => void
}) {
  const t = useT()
  const id = useId()
  const [name, setName] = useState(initial)
  // Each opening starts from the name it was given.
  const [openedWith, setOpenedWith] = useState(open)
  if (open !== openedWith) {
    setOpenedWith(open)
    if (open) setName(initial)
  }
  function submit(event: FormEvent) {
    event.preventDefault()
    const trimmed = name.trim()
    if (trimmed === '') return
    onSubmit(trimmed)
    onClose()
  }
  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next) onClose()
      }}
    >
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
        </DialogHeader>
        <form id={`${id}-form`} className="flex flex-col gap-1.5" onSubmit={submit}>
          <Label htmlFor={`${id}-name`}>{t('list.savedSearches.name')}</Label>
          <Input
            id={`${id}-name`}
            required
            autoFocus
            autoComplete="off"
            maxLength={MAX_SAVED_SEARCH_NAME}
            value={name}
            onChange={(event) => setName(event.target.value)}
          />
        </form>
        <DialogFooter>
          <Button type="submit" form={`${id}-form`} disabled={name.trim() === ''}>
            {submitLabel}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

/** Save search, beside an open search. */
export function SaveSearchButton({
  accountId,
  folder,
  query,
  scope,
  filters,
}: {
  accountId: string
  folder: string
  /** The words, trimmed. */
  query: string
  scope: SearchScope
  filters: SearchFilters | undefined
}) {
  const t = useT()
  const { list, save, fits } = useSavedSearches(accountId)
  const [open, setOpen] = useState(false)
  const reason =
    list.length >= MAX_SAVED_SEARCHES
      ? t('list.savedSearches.full')
      : [...query].length > MAX_SAVED_SEARCH_WORDS
        ? t('list.savedSearches.tooLong')
        : // Measured with the longest name, so whatever name is typed fits.
          !fits([...list, toSaved('x'.repeat(MAX_SAVED_SEARCH_NAME), folder, query, scope, filters)])
          ? t('list.savedSearches.noRoom')
          : undefined
  const suggested = [...(query || filters?.with || filters?.from || filters?.to || '')].slice(0, MAX_SAVED_SEARCH_NAME).join('')
  return (
    <>
      <UnavailableIf reason={reason}>
        <Button
          type="button"
          variant="ghost"
          size="xs"
          className="ms-auto shrink-0 text-muted-foreground hover:text-foreground"
          onClick={() => setOpen(true)}
        >
          <BookmarkPlusIcon />
          {t('list.savedSearches.save')}
        </Button>
      </UnavailableIf>
      <NameDialog
        open={open}
        title={t('list.savedSearches.save')}
        initial={suggested}
        submitLabel={t('common.save')}
        onClose={() => setOpen(false)}
        onSubmit={(name) => save([...list, toSaved(name, folder, query, scope, filters)])}
      />
    </>
  )
}

/** The sidebar's saved searches, under the folders; nothing while there are none. Each opens
 * as its search again; its menu renames, moves and deletes it, and a drag reorders. */
export function SavedSearchList({
  accountId,
  folder,
  search,
  onOpen,
}: {
  accountId: string
  /** The open folder, where an all-folders search opens; `null` off the mail screen. */
  folder: string | null
  /** The open search, to mark the saved one it is. */
  search: MailSearch
  onOpen: (folder: string, search: MailSearch) => void
}) {
  const t = useT()
  const iconOnly = useIconRail()
  const touch = useTouch()
  const notify = useNotify()
  const undoSeconds = usePreference('undoSeconds')
  // Opening runs a search, which asks the server.
  const offlineReason = useOfflineReason()
  const { list, save } = useSavedSearches(accountId)
  // An Undo that runs later puts the search back into the list as it is then.
  const latest = useRef(list)
  useEffect(() => {
    latest.current = list
  })
  const [renaming, setRenaming] = useState<number | null>(null)
  // The search whose actions show in the sheet; kept while it closes so its rows don't empty mid-slide.
  const [sheet, setSheet] = useState<{ index: number; open: boolean } | null>(null)
  const [over, setOver] = useState<{ index: number; edge: 'before' | 'after' } | null>(null)
  const dragging = useRef<number | null>(null)
  const stopDrag = useRef<(() => void) | null>(null)
  const resetDrag = () => {
    stopDrag.current = null
    dragging.current = null
    setOver(null)
  }
  // A drag still live when the list goes away drops its listeners with it.
  useEffect(() => () => stopDrag.current?.(), [])

  if (list.length === 0) return null

  const open = withSearch('', search)
  /** `from` moved to stand at `to` in the list without it. */
  const move = (from: number, to: number) => {
    const next = list.filter((_, index) => index !== from)
    next.splice(to, 0, list[from])
    save(next)
  }
  const remove = (index: number) => {
    const removed = list[index]
    save(list.filter((_, i) => i !== index))
    notify({
      tone: 'neutral',
      text: t('shell.savedSearches.deleted'),
      duration: undoSeconds * 1000,
      action: {
        label: t('notices.undo'),
        onAction: () => {
          const now = latest.current
          save([...now.slice(0, index), removed, ...now.slice(index)].slice(0, MAX_SAVED_SEARCHES))
        },
      },
    })
  }
  const groupsFor = (index: number): MenuAction[][] => [
    [
      { id: 'rename', label: t('shell.folderDialogs.renameMenu'), icon: <PencilIcon />, run: () => setRenaming(index) },
      { id: 'moveUp', label: t('shell.folderDialogs.moveUp'), icon: <ArrowUpIcon />, run: () => move(index, index - 1), disabled: index === 0 },
      {
        id: 'moveDown',
        label: t('shell.folderDialogs.moveDown'),
        icon: <ArrowDownIcon />,
        run: () => move(index, index + 1),
        disabled: index === list.length - 1,
      },
    ],
    [{ id: 'delete', label: t('common.delete'), icon: <Trash2Icon />, destructive: true, run: () => remove(index) }],
  ]
  const sheetSearch = sheet === null ? undefined : list[sheet.index]

  return (
    // Fills the rest of the sidebar, as the folders do without it.
    <SidebarGroup className="flex-1">
      {!iconOnly && <SidebarGroupLabel>{t('shell.savedSearches.label')}</SidebarGroupLabel>}
      <SidebarGroupContent>
        <nav aria-label={t('shell.savedSearches.label')}>
        <SidebarMenu>
          {list.map((saved, index) => {
            const target = saved.scope === 'folder' && saved.folder ? saved.folder : (folder ?? 'INBOX')
            const active =
              folder !== null && open !== '' && withSearch('', searchOf(saved)) === open && sameFolder(target, folder)
            const overHere = over?.index === index ? over : null
            // A finger has no right-click and a long press is hard to discover, so touch gets a
            // visible button for the same actions, as folders do. Not on the icon rail: no room.
            const actionsButton = touch && !iconOnly
            return (
              <ActionMenu
                key={`${index}:${saved.name}`}
                groups={groupsFor(index)}
              >
                <SidebarMenuItem
                  className={cn(iconOnly && 'relative flex flex-col items-center')}
                  onDragOver={(event: DragEvent) => {
                    const from = dragging.current
                    if (!carries(event, SAVED_SEARCH_DRAG_TYPE) || from === null || from === index) return
                    event.preventDefault()
                    event.dataTransfer.dropEffect = 'move'
                    const box = event.currentTarget.getBoundingClientRect()
                    const edge = event.clientY < box.top + box.height / 2 ? 'before' : 'after'
                    if (overHere?.edge !== edge) setOver({ index, edge })
                  }}
                  onDragLeave={(event: DragEvent) => {
                    if (!event.currentTarget.contains(event.relatedTarget as Node | null)) setOver(null)
                  }}
                  onDrop={(event: DragEvent) => {
                    event.preventDefault()
                    const from = dragging.current
                    const edge = overHere?.edge
                    resetDrag()
                    if (from === null || edge === undefined) return
                    // The place among the others: after the drop target, less one if the dragged one was above it.
                    const at = index + (edge === 'after' ? 1 : 0)
                    move(from, from < at ? at - 1 : at)
                  }}
                >
                  {overHere && (
                    <span
                      aria-hidden="true"
                      className={cn(
                        'pointer-events-none absolute inset-x-1 z-10 h-0.5 rounded-full bg-primary',
                        overHere.edge === 'before' ? '-top-px' : '-bottom-px',
                      )}
                    />
                  )}
                  <UnavailableIf reason={offlineReason}>
                    <SidebarMenuButton
                      isActive={active}
                      aria-current={active ? 'true' : undefined}
                      aria-label={saved.name}
                      // Offline the reason takes the name's tooltip place.
                      tooltip={offlineReason === undefined ? { children: saved.name, hidden: !iconOnly } : undefined}
                      draggable
                      onClick={(event: MouseEvent) => {
                        event.preventDefault()
                        onOpen(target, searchOf(saved))
                      }}
                      onDragStart={(event: DragEvent) => {
                        dragging.current = index
                        // dragend can be swallowed; this gives the drag other ways to end.
                        stopDrag.current = whileDragging(resetDrag, { native: true })
                        event.dataTransfer.effectAllowed = 'move'
                        event.dataTransfer.setData(SAVED_SEARCH_DRAG_TYPE, String(index))
                      }}
                      onDragEnd={() => {
                        stopDrag.current?.()
                        resetDrag()
                      }}
                      className={cn(
                        RAIL_BUTTON,
                        'aria-[current=true]:rounded-s-none aria-[current=true]:shadow-[inset_3px_0_0_var(--selection-bar)] aria-[current=true]:rtl:shadow-[inset_-3px_0_0_var(--selection-bar)]',
                        !iconOnly && 'compact:not-pointer-coarse:h-8',
                        actionsButton && 'pe-12',
                      )}
                    >
                      <SearchIcon />
                      {!iconOnly && <span className="truncate">{saved.name}</span>}
                    </SidebarMenuButton>
                  </UnavailableIf>
                  {actionsButton && (
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon"
                      aria-label={t('shell.folderList.moreActions', { folder: saved.name })}
                      aria-haspopup="dialog"
                      className="absolute end-0 top-1/2 -translate-y-1/2 text-muted-foreground"
                      onClick={() => setSheet({ index, open: true })}
                    >
                      <MoreHorizontalIcon />
                    </Button>
                  )}
                </SidebarMenuItem>
              </ActionMenu>
            )
          })}
        </SidebarMenu>
        </nav>
      </SidebarGroupContent>
      <NameDialog
        open={renaming !== null}
        title={t('shell.savedSearches.renameTitle')}
        initial={renaming === null ? '' : (list[renaming]?.name ?? '')}
        submitLabel={t('shell.folderDialogs.rename')}
        onClose={() => setRenaming(null)}
        onSubmit={(name) => {
          if (renaming !== null) save(list.map((saved, index) => (index === renaming ? { ...saved, name } : saved)))
        }}
      />
      <ActionSheet
        open={sheet?.open === true && sheetSearch !== undefined}
        onOpenChange={(next) => setSheet((current) => (current === null ? null : { ...current, open: next }))}
        groups={sheet !== null && sheetSearch ? groupsFor(sheet.index) : []}
        title={sheetSearch?.name}
      />
    </SidebarGroup>
  )
}
