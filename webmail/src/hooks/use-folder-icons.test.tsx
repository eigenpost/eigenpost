import { renderHook } from '@testing-library/react'
import type { ReactNode } from 'react'
import { describe, expect, it, vi } from 'vitest'
import { PreferencesContext, type PreferencesValue } from '@/context/preferences-context'
import { useFolderIcons } from '@/hooks/use-folder-icons'
import type { Folder } from '@eigenpost/api/types'

function icons(stored: Record<string, string>, names: string[]) {
  const setPreference = vi.fn()
  const value = { preferences: { 'folderIcons:a1': stored }, setPreference } as unknown as PreferencesValue
  const folders = names.map((name) => ({ name }) as Folder)
  const { result } = renderHook(() => useFolderIcons('a1', folders), {
    wrapper: ({ children }: { children: ReactNode }) => <PreferencesContext value={value}>{children}</PreferencesContext>,
  })
  return { icons: result.current, setPreference }
}

describe('useFolderIcons', () => {
  it('sets one, keeping the others and dropping folders that are gone', () => {
    const { icons: it, setPreference } = icons({ Work: 'star', Gone: 'key' }, ['Work', 'Bills'])
    it.set('Bills', 'receipt')
    expect(setPreference).toHaveBeenCalledWith('folderIcons:a1', { Work: 'star', Bills: 'receipt' })
  })

  it('removes the field with the last icon', () => {
    const { icons: it, setPreference } = icons({ Work: 'star' }, ['Work'])
    it.set('Work', null)
    expect(setPreference).toHaveBeenCalledWith('folderIcons:a1', null)
  })

  it('a rename moves its icon and those of the folders inside, no others', () => {
    const { icons: it, setPreference } = icons({ Work: 'star', 'Work/Bills': 'receipt', Workshop: 'key' }, [])
    it.rename('Work', 'Jobs', '/')
    expect(setPreference).toHaveBeenCalledWith('folderIcons:a1', { Jobs: 'star', 'Jobs/Bills': 'receipt', Workshop: 'key' })
  })
})
