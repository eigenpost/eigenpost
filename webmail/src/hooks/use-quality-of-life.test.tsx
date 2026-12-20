/** The hooks behind Mark all as read, folder order and missing folders. */
import { act, renderHook } from '@testing-library/react'
import type { ReactNode } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { NotifyContext, type NotifyInput } from '@eigenpost/ui/lib/notify'
import { PreferencesContext, type PreferencesValue } from '@/context/preferences-context'
import { useEnsureFolder } from '@/hooks/use-ensure-folder'
import { useFolderOrder } from '@/hooks/use-folder-order'
import { useMarkAllRead } from '@/hooks/use-mark-all-read'
import { folderOrderKey } from '@/lib/preferences'
import type { Folder } from '@eigenpost/api/types'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return { ...actual, markAllRead: vi.fn(), setFlagsUids: vi.fn(), ensureSpecialFolder: vi.fn() }
})

import { ensureSpecialFolder, markAllRead, setFlagsUids } from '@/lib/api'

function folder(name: string, extra: Partial<Folder> = {}): Folder {
  return { name, delimiter: '/', attributes: [], uidValidity: 7, exists: 10, unseen: 3, uidNext: 42, ...extra }
}

describe('useMarkAllRead', () => {
  const notices: NotifyInput[] = []
  const wrapper = ({ children }: { children: ReactNode }) => (
    <NotifyContext
      value={(input) => {
        notices.push(input)
        return () => {}
      }}
    >
      {children}
    </NotifyContext>
  )

  beforeEach(() => {
    notices.length = 0
    vi.mocked(markAllRead).mockReset()
    vi.mocked(setFlagsUids).mockReset()
  })

  it('marks the folder as the list saw it, and Undo unmarks exactly those', async () => {
    vi.mocked(markAllRead).mockResolvedValue({ count: 3, uids: [[2, 3], [5, 5]] })
    vi.mocked(setFlagsUids).mockResolvedValue()
    const onChanged = vi.fn()
    const { result } = renderHook(() => useMarkAllRead({ accountId: 'a1', onChanged }), { wrapper })

    await act(() => result.current(folder('INBOX')))

    expect(markAllRead).toHaveBeenCalledWith('a1', 'INBOX', { uidValidity: 7, uidNext: 42 })
    expect(onChanged).toHaveBeenCalledWith('INBOX', true)
    expect(notices.at(-1)).toMatchObject({ tone: 'success', text: 'Marked 3 as read', action: { label: 'Undo' } })

    await act(() => notices.at(-1)?.action?.onAction())

    expect(setFlagsUids).toHaveBeenCalledWith('a1', 'INBOX', {
      uidValidity: 7,
      uids: [[2, 3], [5, 5]],
      add: [],
      remove: ['\\Seen'],
    })
    expect(onChanged).toHaveBeenLastCalledWith('INBOX', false, [[2, 3], [5, 5]])
  })

  it('says so when nothing was unread, with no Undo', async () => {
    vi.mocked(markAllRead).mockResolvedValue({ count: 0 })
    const { result } = renderHook(() => useMarkAllRead({ accountId: 'a1', onChanged: vi.fn() }), { wrapper })

    await act(() => result.current(folder('INBOX')))

    expect(notices.at(-1)).toMatchObject({ tone: 'neutral', text: 'Nothing unread' })
    expect(notices.at(-1)?.action).toBeUndefined()
  })
})

describe('useFolderOrder', () => {
  function setup(stored?: string[]) {
    const setFolderOrder = vi.fn()
    const value: PreferencesValue = {
      preferences: stored ? { [folderOrderKey('a1')]: stored } : {},
      setPreference: vi.fn(),
      resetLayout: vi.fn(),
      setFolderOrder,
      setNotifyFolders: vi.fn(), setSavedSearches: vi.fn(),
    }
    const wrapper = ({ children }: { children: ReactNode }) => <PreferencesContext value={value}>{children}</PreferencesContext>
    // As shown: special folders first, then the person's own.
    const shown = [folder('INBOX'), folder('Trash', { attributes: ['\\Trash'] }), folder('Bills'), folder('Projects'), folder('Work')]
    const { result } = renderHook(() => useFolderOrder('a1', shown), { wrapper })
    return { order: result.current, setFolderOrder }
  }

  it('lists every folder but the Rejects shown inside Spam', () => {
    expect(setup().order.names).toEqual(['INBOX', 'Trash', 'Bills', 'Projects', 'Work'])
    const { result } = renderHook(() =>
      useFolderOrder('a1', [folder('INBOX'), folder('Rejects')], { trash: null, archive: null, rejects: 'Rejects' }),
    )
    expect(result.current.names).toEqual(['INBOX'])
  })

  it('moves a folder among those it is listed with, past the hidden ones', () => {
    const setFolderOrder = vi.fn()
    const wrapper = ({ children }: { children: ReactNode }) => (
      <PreferencesContext value={{ preferences: {}, setFolderOrder } as unknown as PreferencesValue}>{children}</PreferencesContext>
    )
    const shown = { attributes: ['\\Subscribed'] }
    const { result } = renderHook(() => useFolderOrder('a1', [folder('INBOX'), folder('Bills', shown), folder('Old'), folder('Work', shown)]), { wrapper })
    expect(result.current.peers('Work')).toEqual(['INBOX', 'Bills', 'Work'])
    result.current.moveUp('Work')
    expect(setFolderOrder).toHaveBeenLastCalledWith('a1', ['INBOX', 'Work', 'Bills', 'Old'])
  })

  it('moves a folder up, down or before another, writing the whole order', () => {
    const { order, setFolderOrder } = setup()
    order.moveUp('Work')
    expect(setFolderOrder).toHaveBeenLastCalledWith('a1', ['INBOX', 'Trash', 'Bills', 'Work', 'Projects'])
    order.moveDown('Bills')
    expect(setFolderOrder).toHaveBeenLastCalledWith('a1', ['INBOX', 'Trash', 'Projects', 'Bills', 'Work'])
    order.move('Work', 'Bills')
    expect(setFolderOrder).toHaveBeenLastCalledWith('a1', ['INBOX', 'Trash', 'Work', 'Bills', 'Projects'])
    order.move('Bills', null)
    expect(setFolderOrder).toHaveBeenLastCalledWith('a1', ['INBOX', 'Trash', 'Projects', 'Work', 'Bills'])
    order.moveDown('INBOX')
    expect(setFolderOrder).toHaveBeenLastCalledWith('a1', ['Trash', 'INBOX', 'Bills', 'Projects', 'Work'])
  })

  it('does nothing at either end', () => {
    const { order, setFolderOrder } = setup()
    order.moveUp('INBOX')
    order.moveDown('Work')
    expect(setFolderOrder).not.toHaveBeenCalled()
  })

  it('keeps a renamed folder’s place', () => {
    const { order, setFolderOrder } = setup(['Work', 'Bills'])
    order.rename('Bills', 'Invoices')
    expect(setFolderOrder).toHaveBeenCalledWith('a1', ['Work', 'Invoices'])
  })
})

describe('useEnsureFolder', () => {
  beforeEach(() => vi.mocked(ensureSpecialFolder).mockReset())

  it('has the server make a missing one, then refreshes the folders', async () => {
    vi.mocked(ensureSpecialFolder).mockResolvedValue('Archive')
    const onCreated = vi.fn()
    const { result } = renderHook(() => useEnsureFolder('a1', onCreated, vi.fn()))
    await expect(result.current('archive')).resolves.toBe('Archive')
    expect(ensureSpecialFolder).toHaveBeenCalledWith('a1', 'archive')
    expect(onCreated).toHaveBeenCalledTimes(1)
  })
})
