/**
 * Right-click menus: an element's own actions where the pointer already is, also opened by
 * a long press on touch and by the context-menu key or Shift+F10. Wrap only the element
 * itself: inside a trigger the browser's own menu never opens, so a text field or the mail's
 * content must stay outside it. The innermost menu wins.
 */
import { Fragment, useState, type ReactElement, type ReactNode } from 'react'
import {
  ContextMenu,
  ContextMenuContent,
  ContextMenuItem,
  ContextMenuSeparator,
  ContextMenuTrigger,
} from '@eigenpost/ui/components/context-menu'
import { UnavailableMenuItem } from '@eigenpost/ui/components/unavailable'
import { ActionSheet } from '@/components/action-sheet'
import {
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
} from '@eigenpost/ui/components/dropdown-menu'
import { useTouch } from '@eigenpost/ui/hooks/use-touch'

export interface MenuAction {
  id: string
  label: string
  icon?: ReactNode
  run: () => void
  disabled?: boolean
  /** Shown disabled with this reason, for an action the account can't do here. */
  unavailableReason?: string
  destructive?: boolean
  /** One of a group of choices (an answer): the group shows which is chosen. */
  checked?: boolean
  /** A list to pick from instead (Move): `run` is unused. */
  submenu?: { id: string; label: string; icon?: ReactNode; run: () => void }[]
}

/** Groups split by separators. Fewer than two actions, or none that can run now and none
 * with a reason to read: no menu, and the browser's opens. `onOpen` hears the menu or sheet open,
 * for an element that must drop a press it already began (a drag). */
export function ActionMenu({
  groups,
  onOpen,
  children,
}: {
  groups: MenuAction[][]
  onOpen?: () => void
  children: ReactElement
}) {
  const touch = useTouch()
  const [sheetOpen, setSheetOpen] = useState(false)
  const shown = groups.filter((group) => group.length > 0)
  const all = shown.flat()
  if (all.length < 2 || all.every((action) => action.disabled && action.unavailableReason === undefined)) return children
  if (touch) {
    // The context menu stays shut and only reports that it was asked for: its trigger already
    // tells a long press from a scroll and catches the context-menu key, and the sheet then
    // opens in its place, with no submenu a finger would have to hold open.
    return (
      <>
        <ContextMenu
          open={false}
          onOpenChange={(open) => {
            if (!open) return
            onOpen?.()
            setSheetOpen(true)
          }}
        >
          <ContextMenuTrigger render={children} />
        </ContextMenu>
        <ActionSheet open={sheetOpen} onOpenChange={setSheetOpen} groups={shown} />
      </>
    )
  }
  return (
    <ContextMenu onOpenChange={(open) => open && onOpen?.()}>
      <ContextMenuTrigger render={children} />
      <ContextMenuContent>
        {shown.map((group, index) => (
          <Fragment key={group[0].id}>
            {index > 0 && <ContextMenuSeparator />}
            <ChoiceGroup group={group}>
              {group.map((action) =>
                action.unavailableReason !== undefined ? (
                  <UnavailableMenuItem key={action.id} reason={action.unavailableReason} icon={action.icon}>
                    {action.label}
                  </UnavailableMenuItem>
                ) : action.submenu ? (
                  <DropdownMenuSub key={action.id}>
                    <DropdownMenuSubTrigger disabled={action.disabled}>
                      {action.icon}
                      {action.label}
                    </DropdownMenuSubTrigger>
                    <DropdownMenuSubContent className="max-h-80">
                      {action.submenu.map((entry) => (
                        <ContextMenuItem key={entry.id} onClick={entry.run}>
                          {entry.icon}
                          {entry.label}
                        </ContextMenuItem>
                      ))}
                    </DropdownMenuSubContent>
                  </DropdownMenuSub>
                ) : action.checked !== undefined ? (
                  <DropdownMenuRadioItem key={action.id} value={action.id} disabled={action.disabled} closeOnClick onClick={action.run}>
                    {action.icon}
                    {action.label}
                  </DropdownMenuRadioItem>
                ) : (
                  <ContextMenuItem
                    key={action.id}
                    disabled={action.disabled}
                    variant={action.destructive ? 'destructive' : 'default'}
                    onClick={action.run}
                  >
                    {action.icon}
                    {action.label}
                  </ContextMenuItem>
                ),
              )}
            </ChoiceGroup>
          </Fragment>
        ))}
      </ContextMenuContent>
    </ContextMenu>
  )
}

/** A group of choices as one radio group, the chosen one checked; any other group as it is. */
function ChoiceGroup({ group, children }: { group: MenuAction[]; children: ReactNode }) {
  if (group.every((action) => action.checked === undefined)) return children
  return <DropdownMenuRadioGroup value={group.find((action) => action.checked)?.id ?? null}>{children}</DropdownMenuRadioGroup>
}
