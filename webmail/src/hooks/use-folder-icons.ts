/**
 * The icon the person gave their folders, per account, kept in their preferences so every
 * device shows the same.
 */
import { useContext } from 'react'
import { PreferencesContext } from '@/context/preferences-context'
import type { Folder } from '@eigenpost/api/types'
import { folderIconsKey, folderIconsOf } from '@/lib/preferences'

export interface FolderIcons {
  of: (name: string) => string | undefined
  /** `null` is the plain folder. */
  set: (name: string, icon: string | null) => void
  /** A rename keeps the icon, of the folders inside too. */
  rename: (from: string, to: string, delimiter: string) => void
}

export function useFolderIcons(accountId: string, folders: Folder[] | null): FolderIcons {
  const preferences = useContext(PreferencesContext)
  const stored = new Map(Object.entries(preferences ? folderIconsOf(preferences.preferences, accountId) : {}))

  function save(icons: [string, string][]) {
    preferences?.setPreference(folderIconsKey(accountId), icons.length === 0 ? null : Object.fromEntries(icons))
  }

  return {
    of: (name) => stored.get(name),
    set: (name, icon) => {
      // Saving also drops folders that are gone.
      const there = new Set(folders?.map((folder) => folder.name))
      const kept = [...stored].filter(([folder]) => folder !== name && (folders === null || there.has(folder)))
      save(icon === null ? kept : [...kept, [name, icon]])
    },
    rename: (from, to, delimiter) => {
      const moves = (name: string) => name === from || (delimiter !== '' && name.startsWith(from + delimiter))
      if (![...stored.keys()].some(moves)) return
      save([...stored].map(([name, icon]) => [moves(name) ? to + name.slice(from.length) : name, icon]))
    },
  }
}
