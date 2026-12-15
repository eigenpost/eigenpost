/**
 * What has to happen to open composes before an update reloads the page: every screen that holds
 * composes saves them, and names the drafts the mail screen should reopen after the reload.
 */
import { useEffect, useRef } from 'react'
import { inSession, readStoredJson, writeStored } from '@/lib/stored'

export type SavedForUpdate = { saved: true; reopen: number[] } | { saved: false }

type SaveForUpdate = () => Promise<SavedForUpdate>

const savers = new Set<SaveForUpdate>()

/** Keeps the latest `save` registered while the calling screen is mounted. */
export function useSaveBeforeUpdate(save: SaveForUpdate) {
  const latest = useRef(save)
  useEffect(() => {
    latest.current = save
  })
  useEffect(() => {
    const entry: SaveForUpdate = () => latest.current()
    savers.add(entry)
    return () => {
      savers.delete(entry)
    }
  }, [])
}

/** Saves every registered screen's composes at once; not saved if any one of them failed. */
export async function saveOpenDraftsForUpdate(): Promise<SavedForUpdate> {
  const results = await Promise.all([...savers].map((save) => save()))
  const reopen: number[] = []
  for (const result of results) {
    if (!result.saved) return { saved: false }
    reopen.push(...result.reopen)
  }
  return { saved: true, reopen }
}

const REOPEN_KEY = 'eigenpost-reopen-drafts'

/** Remembers the drafts to reopen across the reload. Storage can be refused (private modes); the
 * drafts are saved either way and stay in Drafts. */
export function writeReopenDrafts(uids: number[]) {
  writeStored(inSession, REOPEN_KEY, uids.length === 0 ? null : JSON.stringify(uids))
}

/** The drafts to reopen after an update, read once: the key goes, so a later reload opens nothing. */
export function takeReopenDrafts(): number[] {
  const parsed = readStoredJson(inSession, REOPEN_KEY)
  writeStored(inSession, REOPEN_KEY, null)
  if (!Array.isArray(parsed)) return []
  return parsed.filter((uid): uid is number => typeof uid === 'number' && Number.isInteger(uid) && uid > 0)
}
