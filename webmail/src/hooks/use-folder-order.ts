/**
 * The folders in the order the person chose, per account, kept in their preferences so every
 * device shows the same (`sortFolders`). Refused has no place of its own: it stays with Spam.
 */
import { useContext } from 'react'
import { PreferencesContext } from '@/context/preferences-context'
import type { Folder, SpecialFolders } from '@eigenpost/api/types'
import { folderRole, isSystemFolder, SUBSCRIBED_ATTRIBUTE } from '@/lib/folder-role'
import { folderOrderOf } from '@/lib/preferences'

export interface FolderOrder {
  /** The folders that can be moved, as shown. */
  names: string[]
  /** Puts `name` before `before`, or last for `null`. */
  move: (name: string, before: string | null) => void
  /** The folders listed with `name`, as shown: hidden ones are a list of their names. */
  peers: (name: string) => string[]
  moveUp: (name: string) => void
  moveDown: (name: string) => void
  /** A rename keeps the folder's place. */
  rename: (from: string, to: string) => void
}

/** `folders` as shown (sorted); without a `PreferencesProvider` nothing is saved. */
export function useFolderOrder(accountId: string, folders: Folder[] | null, specialFolders: SpecialFolders | null = null): FolderOrder {
  const preferences = useContext(PreferencesContext)
  const movable = (folders ?? []).filter((folder) => folderRole(folder.name, folder.attributes, specialFolders?.rejects) !== 'rejects')
  const names = movable.map((folder) => folder.name)

  function peers(name: string): string[] {
    const subscribed = (folder: Folder) => folder.attributes.includes(SUBSCRIBED_ATTRIBUTE)
    // A server that reports no subscriptions hides nothing.
    const hides = movable.some(subscribed)
    const hidden = (folder: Folder) => hides && !subscribed(folder) && !isSystemFolder(folder, specialFolders)
    const group = movable.filter(hidden).map((folder) => folder.name)
    return group.includes(name) ? group : names.filter((candidate) => !group.includes(candidate))
  }

  // The whole current list is written each time, which also drops folders that are gone.
  function save(order: string[]) {
    preferences?.setFolderOrder(accountId, order)
  }

  function move(name: string, before: string | null) {
    if (name === before) return
    const rest = names.filter((candidate) => candidate !== name)
    const index = before === null ? rest.length : rest.indexOf(before)
    if (index === -1) return
    rest.splice(index, 0, name)
    save(rest)
  }

  return {
    names,
    move,
    peers,
    moveUp: (name) => {
      const row = peers(name)
      const index = row.indexOf(name)
      if (index > 0) move(name, row[index - 1])
    },
    moveDown: (name) => {
      const row = peers(name)
      const next = row[row.indexOf(name) + 1]
      if (next !== undefined) move(name, names[names.indexOf(next) + 1] ?? null)
    },
    rename: (from, to) => {
      const stored = preferences ? folderOrderOf(preferences.preferences, accountId) : null
      if (stored?.includes(from)) save(stored.map((name) => (name === from ? to : name)))
    },
  }
}
