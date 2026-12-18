/** The message list with conversations on: the rows, actions on their members, and Mute. */
import { act, render, screen, fireEvent, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createRef, type ReactNode } from 'react'
import { MemoryRouter } from 'react-router'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { MessageList, type MessageListHandle } from '@/components/message-list'
import { NotifyProvider } from '@eigenpost/ui/components/notice-host'
import type { ConversationListResponse, ConversationRow, Folder, MessageSummary } from '@eigenpost/api/types'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return { ...actual, listConversations: vi.fn(), listMessages: vi.fn(), listMessagesByUid: vi.fn(), bulkMessageAction: vi.fn(), fetchPreviews: vi.fn() }
})

import { bulkMessageAction, listConversations, listMessages, listMessagesByUid } from '@/lib/api'

const mockedListConversations = vi.mocked(listConversations)
const mockedBulk = vi.mocked(bulkMessageAction)

class FakeIntersectionObserver {
  observe = vi.fn()
  unobserve = vi.fn()
  disconnect = vi.fn()
  takeRecords = vi.fn(() => [])
  root = null
  rootMargin = ''
  thresholds: number[] = []
}

function Providers({ children }: { children: ReactNode }) {
  return (
    <MemoryRouter>
      <NotifyProvider>{children}</NotifyProvider>
    </MemoryRouter>
  )
}

function latest(uid: number, subject: string, flags: string[] = []): MessageSummary {
  return {
    uid,
    envelope: {
      from: [{ name: 'Bob Example', mailbox: 'bob', host: 'example.com', email: 'bob@example.com' }],
      to: [{ name: '', mailbox: 'alice', host: 'example.com', email: 'alice@example.com' }],
      subject,
      date: '2026-10-27T10:00:00Z',
    },
    flags,
    size: 100,
    snippet: `${subject} preview`,
    hasAttachments: false,
  }
}

const ref = (folder: string, uid: number, uidValidity = 7) => ({ folder, uid, uidValidity })

/** Plan: three members, one of them the person's own copy in Sent; unread, with a file. */
const plan: ConversationRow = {
  latest: latest(30, 'Re: Plan'),
  count: 3,
  participants: [
    { name: 'Bob Example', address: 'bob@example.com' },
    { name: '', address: 'Alice@Example.com' },
    { name: '', address: 'team@example.org' },
  ],
  unread: true,
  flagged: false,
  hasAttachments: true,
  members: [ref('INBOX', 25), ref('Sent', 4, 3), ref('INBOX', 30)],
}

/** Lunch: one read message. */
const lunch: ConversationRow = {
  latest: { ...latest(20, 'Lunch', ['\\Seen']), envelope: { ...latest(20, 'Lunch').envelope, date: '2026-10-26T10:00:00Z' } },
  count: 1,
  participants: [{ name: 'Bob Example', address: 'bob@example.com' }],
  unread: false,
  flagged: false,
  hasAttachments: false,
  members: [ref('INBOX', 20)],
}

function page(conversations: ConversationRow[]): ConversationListResponse {
  return { uidValidity: 7, conversations }
}

const folders: Folder[] = ['INBOX', 'Archive', 'Projects', 'Sent', 'Trash'].map((name) => ({
  name,
  delimiter: '/',
  attributes: [],
  uidValidity: 1,
  exists: 0,
  unseen: 0,
  uidNext: 1,
}))

function renderList({ keywords = true, onForwardSelected }: { keywords?: boolean; onForwardSelected?: () => void } = {}) {
  const handle = createRef<MessageListHandle>()
  render(
    <MessageList
      ref={handle}
      accountId="test"
      folder="INBOX"
      selectedKey={null}
      onSelectMessage={vi.fn()}
      specialFolders={{ trash: 'Trash', archive: 'Archive' }}
      folders={keywords ? folders : folders.map((folder) => ({ ...folder, keywords: false }))}
      conversations
      ownAddresses={['alice@example.com']}
      onForwardSelected={onForwardSelected}
    />,
    { wrapper: Providers },
  )
  return handle
}

const planCheckbox = () => screen.getByRole('checkbox', { name: 'Select conversation from Bob, team@example.org, me: Re: Plan' })
const planRow = () => planCheckbox().closest('li') as HTMLElement

beforeEach(() => {
  // A new body each time, as a real response is.
  mockedListConversations.mockReset().mockImplementation(() => Promise.resolve(page([plan, lunch])))
  mockedBulk.mockReset()
  vi.mocked(listMessages).mockReset()
  vi.mocked(listMessagesByUid).mockReset()
  vi.stubGlobal('IntersectionObserver', FakeIntersectionObserver)
})

describe('MessageList with conversations', () => {
  it('pages conversations, not messages', async () => {
    renderList()
    await screen.findByText('Re: Plan')
    expect(mockedListConversations).toHaveBeenCalledWith('test', 'INBOX', { limit: 50, before: undefined, deferPreviews: true })
    expect(listMessages).not.toHaveBeenCalled()
  })

  it('shows a new message before the reloaded page answers, then that page', async () => {
    const handle = renderList()
    await screen.findByText('Re: Plan')
    let answer = (_: ConversationListResponse) => {}
    mockedListConversations.mockImplementation(
      () =>
        new Promise((resolve) => {
          answer = resolve
        }),
    )
    const reply = { ...latest(31, 'Re: Re: Plan'), envelope: { ...latest(31, 'Re: Re: Plan').envelope, date: '2026-10-28T10:00:00Z' } }
    act(() => handle.current?.applyLive.insert([reply], 7))
    expect(screen.getByRole('checkbox', { name: /Re: Re: Plan/ })).toBeInTheDocument()
    expect(screen.getAllByRole('listitem')).toHaveLength(3)

    const joined = { ...plan, latest: reply, count: 4, members: [...plan.members, ref('INBOX', 31)] }
    act(() => answer(page([joined, lunch])))
    await waitFor(() => expect(screen.getAllByRole('listitem')).toHaveLength(2))
    // Named again later, it is already in its conversation.
    act(() => handle.current?.applyLive.insert([latest(25, 'Plan')], 7))
    expect(screen.getAllByRole('listitem')).toHaveLength(2)
  })

  it('shows a partial first page at once, and the complete one when it comes', async () => {
    let complete = (_: ConversationListResponse) => {}
    mockedListConversations.mockImplementation((_account, _folder, window) =>
      window?.complete
        ? new Promise((resolve) => {
            complete = resolve
          })
        : Promise.resolve({ ...page([{ ...plan, count: 2 }, lunch]), partial: true }),
    )
    renderList()
    await screen.findByText('Re: Plan')
    expect(within(planRow()).getByText('2 messages')).toBeInTheDocument()

    act(() => complete(page([plan, lunch])))
    expect(await within(planRow()).findByText('3 messages')).toBeInTheDocument()
    expect(mockedListConversations).toHaveBeenCalledTimes(2)
  })

  it("shows the people with 'me' last, the count over 1, the latest subject and preview, and the marks", async () => {
    renderList()
    await screen.findByText('Re: Plan')

    const row = within(planRow())
    expect(row.getByTitle('Bob, team@example.org, me')).toBeInTheDocument()
    expect(row.getByText('3')).toBeInTheDocument()
    expect(row.getByText('3 messages')).toHaveClass('sr-only')
    // The count follows the names inside their truncating box, not at the row's end.
    expect(row.getByTitle('Bob, team@example.org, me').parentElement).toContainElement(row.getByText('3'))
    expect(row.getByText('Re: Plan preview')).toBeInTheDocument()
    expect(row.getByRole('img', { name: 'Unread' })).toBeInTheDocument()
    expect(row.getByLabelText('Has attachments')).toBeInTheDocument()

    const lunchRow = within(screen.getByRole('checkbox', { name: 'Select message from Bob: Lunch' }).closest('li') as HTMLElement)
    expect(lunchRow.queryByText('1')).not.toBeInTheDocument()
    expect(lunchRow.queryByRole('img', { name: 'Unread' })).not.toBeInTheDocument()
    expect(lunchRow.queryByLabelText('Has attachments')).not.toBeInTheDocument()
  })

  it('archive moves only the members in the folder read, and Undo moves exactly those back', async () => {
    mockedBulk
      .mockResolvedValueOnce({
        results: [
          { folder: 'INBOX', uid: 25, error: null, newUid: 900, uidValidity: 9 },
          { folder: 'INBOX', uid: 30, error: null, newUid: 901, uidValidity: 9 },
        ],
      })
      .mockResolvedValueOnce({
        results: [
          { folder: 'Archive', uid: 900, error: null, newUid: 40, uidValidity: 7 },
          { folder: 'Archive', uid: 901, error: null, newUid: 41, uidValidity: 7 },
        ],
      })
    renderList()
    await screen.findByText('Re: Plan')

    fireEvent.click(planCheckbox())
    fireEvent.click(screen.getByRole('button', { name: 'Archive' }))

    await waitFor(() => expect(screen.queryByText('Re: Plan')).not.toBeInTheDocument())
    expect(mockedBulk).toHaveBeenCalledWith('test', {
      action: 'move',
      targets: [ref('INBOX', 25), ref('INBOX', 30)],
      destFolder: 'Archive',
    })
    expect(screen.getByText('2 messages moved')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Undo' }))

    await screen.findByText('Re: Plan')
    expect(mockedBulk).toHaveBeenLastCalledWith('test', {
      action: 'move',
      targets: [
        { folder: 'Archive', uid: 900, uidValidity: 9 },
        { folder: 'Archive', uid: 901, uidValidity: 9 },
      ],
      destFolder: 'INBOX',
    })
    // Back under its members' new UIDs: the row is keyed by its latest member's.
    fireEvent.click(planCheckbox())
    mockedBulk.mockResolvedValueOnce({ results: [] })
    fireEvent.click(screen.getByRole('button', { name: 'Mark as read' }))
    await waitFor(() => expect(mockedBulk).toHaveBeenCalledTimes(3))
    expect(mockedBulk.mock.calls[2][1].targets).toEqual([ref('INBOX', 40), ref('Sent', 4, 3), ref('INBOX', 41)])
  })

  it('delete sends the members in the folder read', async () => {
    mockedBulk.mockResolvedValueOnce({
      results: [
        { folder: 'INBOX', uid: 25, error: null, newUid: 900, uidValidity: 9 },
        { folder: 'INBOX', uid: 30, error: null, newUid: 901, uidValidity: 9 },
      ],
    })
    renderList()
    await screen.findByText('Re: Plan')

    fireEvent.click(planCheckbox())
    fireEvent.click(screen.getByRole('button', { name: 'Delete' }))

    await waitFor(() => expect(screen.queryByText('Re: Plan')).not.toBeInTheDocument())
    expect(mockedBulk).toHaveBeenCalledWith('test', { action: 'delete', targets: [ref('INBOX', 25), ref('INBOX', 30)] })
    expect(screen.getByText('2 messages deleted')).toBeInTheDocument()
    expect(screen.getByText('Lunch')).toBeInTheDocument()
  })

  it('a conversation only partly moved loads the list again', async () => {
    mockedBulk.mockResolvedValueOnce({
      results: [
        { folder: 'INBOX', uid: 25, error: null, newUid: 900, uidValidity: 9 },
        { folder: 'INBOX', uid: 30, error: 'not_found', newUid: null },
      ],
    })
    renderList()
    await screen.findByText('Re: Plan')
    expect(mockedListConversations).toHaveBeenCalledTimes(1)

    fireEvent.click(planCheckbox())
    fireEvent.click(screen.getByRole('button', { name: 'Archive' }))

    await waitFor(() => expect(mockedListConversations).toHaveBeenCalledTimes(2))
    expect(await screen.findByText('Re: Plan')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Undo' })).not.toBeInTheDocument()
  })

  it('mark read takes every member, Sent included, and the row follows', async () => {
    mockedBulk.mockResolvedValueOnce({
      results: [
        { folder: 'INBOX', uid: 25, error: null },
        { folder: 'Sent', uid: 4, error: null },
        { folder: 'INBOX', uid: 30, error: null },
      ],
    })
    renderList()
    await screen.findByText('Re: Plan')

    fireEvent.click(planCheckbox())
    fireEvent.click(screen.getByRole('button', { name: 'Mark as read' }))

    await waitFor(() => expect(within(planRow()).queryByRole('img', { name: 'Unread' })).not.toBeInTheDocument())
    expect(mockedBulk).toHaveBeenCalledWith('test', {
      action: 'set_flags',
      targets: [ref('INBOX', 25), ref('Sent', 4, 3), ref('INBOX', 30)],
      add: ['\\Seen'],
      remove: [],
    })
  })

  it('flag takes every member, and the selection then offers Unflag', async () => {
    mockedBulk.mockResolvedValueOnce({
      results: [
        { folder: 'INBOX', uid: 25, error: null },
        { folder: 'Sent', uid: 4, error: null },
        { folder: 'INBOX', uid: 30, error: null },
      ],
    })
    renderList()
    await screen.findByText('Re: Plan')

    fireEvent.click(planCheckbox())
    fireEvent.click(screen.getByRole('button', { name: 'Flag' }))

    await waitFor(() =>
      expect(mockedBulk).toHaveBeenCalledWith('test', {
        action: 'set_flags',
        targets: [ref('INBOX', 25), ref('Sent', 4, 3), ref('INBOX', 30)],
        add: ['\\Flagged'],
        remove: [],
      }),
    )
    fireEvent.click(planCheckbox())
    expect(screen.getByRole('button', { name: 'Unflag' })).toBeInTheDocument()
  })

  it('a flagged or unread conversation sets the selection toggles', async () => {
    mockedListConversations.mockResolvedValue(page([{ ...plan, unread: false, flagged: true }]))
    renderList()
    await screen.findByText('Re: Plan')

    fireEvent.click(planCheckbox())

    expect(screen.getByRole('button', { name: 'Mark as unread' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Unflag' })).toBeInTheDocument()
  })

  it('ticking two conversations acts on both sets of members', async () => {
    mockedBulk.mockResolvedValueOnce({
      results: [25, 30, 20].map((uid) => ({ folder: 'INBOX', uid, error: null, newUid: uid + 800, uidValidity: 9 })),
    })
    renderList()
    await screen.findByText('Re: Plan')

    fireEvent.click(planCheckbox())
    fireEvent.click(screen.getByRole('checkbox', { name: 'Select message from Bob: Lunch' }))
    fireEvent.click(screen.getByRole('button', { name: 'Archive' }))

    await waitFor(() => expect(screen.queryByText('Lunch')).not.toBeInTheDocument())
    expect(mockedBulk).toHaveBeenCalledWith('test', {
      action: 'move',
      targets: [ref('INBOX', 25), ref('INBOX', 30), ref('INBOX', 20)],
      destFolder: 'Archive',
    })
    expect(screen.queryByText('Re: Plan')).not.toBeInTheDocument()
    expect(screen.getByText('3 messages moved')).toBeInTheDocument()
  })

  describe('Spam', () => {
    const withSpam: Folder[] = [
      ...folders,
      { name: 'Bulk', delimiter: '/', attributes: ['\\Junk'], uidValidity: 1, exists: 0, unseen: 0, uidNext: 1 },
    ]

    it('a ticked conversation goes to Spam by the members in the folder read; Sent copies stay', async () => {
      mockedBulk.mockResolvedValueOnce({
        results: [
          { folder: 'INBOX', uid: 25, error: null, newUid: 90, uidValidity: 9 },
          { folder: 'INBOX', uid: 30, error: null, newUid: 91, uidValidity: 9 },
        ],
      })
      render(
        <MessageList
          accountId="test"
          folder="INBOX"
          selectedKey={null}
          onSelectMessage={vi.fn()}
          specialFolders={{ trash: 'Trash', archive: 'Archive' }}
          folders={withSpam}
          conversations
          ownAddresses={['alice@example.com']}
        />,
        { wrapper: Providers },
      )
      await screen.findByText('Re: Plan')

      fireEvent.click(planCheckbox())
      fireEvent.click(screen.getByRole('button', { name: 'Report spam' }))

      await screen.findByText('Marked as spam')
      expect(mockedBulk).toHaveBeenCalledWith('test', { action: 'spam', targets: [ref('INBOX', 25), ref('INBOX', 30)] })
      await waitFor(() => expect(screen.queryByText('Re: Plan')).not.toBeInTheDocument())
      expect(screen.getByRole('button', { name: 'Undo' })).toBeInTheDocument()
    })
  })
})

describe('Mute', () => {
  /** Two members, one of them the person's own copy in Sent. */
  function mutable(muted: boolean): ConversationRow {
    return {
      latest: latest(30, 'Plan', ['\\Seen']),
      count: 2,
      participants: [{ name: 'Bob Example', address: 'bob@example.com' }],
      unread: false,
      flagged: false,
      muted,
      hasAttachments: false,
      members: [ref('Sent', 4, 3), ref('INBOX', 30)],
    }
  }

  const muteRow = () => screen.getByText('Plan').closest('li') as HTMLElement
  const allDone = { results: [{ folder: 'Sent', uid: 4, error: null }, { folder: 'INBOX', uid: 30, error: null }] }

  function setFlags(add: string[], remove: string[]) {
    return { action: 'set_flags', targets: [ref('Sent', 4, 3), ref('INBOX', 30)], add, remove }
  }

  beforeEach(() => {
    mockedListConversations.mockImplementation(() => Promise.resolve(page([mutable(false)])))
  })

  it('mutes from the row menu: every member gets $Muted, the row shows it, and Undo takes it off', async () => {
    mockedBulk.mockResolvedValue(allDone)
    renderList()
    await screen.findByText('Plan')
    expect(within(muteRow()).queryByRole('img', { name: 'Muted' })).not.toBeInTheDocument()

    fireEvent.contextMenu(muteRow())
    await userEvent.click(await screen.findByRole('menuitem', { name: 'Mute' }))

    expect(await screen.findByText('Muted', { selector: ':not([role=img])' })).toBeInTheDocument()
    expect(mockedBulk).toHaveBeenCalledWith('test', setFlags(['$Muted'], []))
    expect(within(muteRow()).getByRole('img', { name: 'Muted' })).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Undo' }))

    await waitFor(() => expect(mockedBulk).toHaveBeenLastCalledWith('test', setFlags([], ['$Muted'])))
    await waitFor(() => expect(within(muteRow()).queryByRole('img', { name: 'Muted' })).not.toBeInTheDocument())
    // Undo says nothing of its own.
    expect(screen.queryByText('Unmuted')).not.toBeInTheDocument()
  })

  it('offers Unmute on a muted conversation, and says Unmuted', async () => {
    mockedListConversations.mockImplementation(() => Promise.resolve(page([mutable(true)])))
    mockedBulk.mockResolvedValue(allDone)
    renderList()
    await screen.findByText('Plan')
    expect(within(muteRow()).getByRole('img', { name: 'Muted' })).toBeInTheDocument()

    fireEvent.contextMenu(muteRow())
    await userEvent.click(await screen.findByRole('menuitem', { name: 'Unmute' }))

    expect(await screen.findByText('Unmuted')).toBeInTheDocument()
    expect(mockedBulk).toHaveBeenCalledWith('test', setFlags([], ['$Muted']))
  })

  it('mutes the ticked conversations from the selection bar', async () => {
    mockedBulk.mockResolvedValue(allDone)
    renderList()
    await screen.findByText('Plan')

    fireEvent.click(within(muteRow()).getByRole('checkbox'))
    fireEvent.click(screen.getByRole('button', { name: 'Mute' }))

    await waitFor(() => expect(mockedBulk).toHaveBeenCalledWith('test', setFlags(['$Muted'], [])))
    expect(await screen.findByRole('button', { name: 'Undo' })).toBeInTheDocument()
  })

  describe('Forward as attachment on a ticked conversation', () => {
    async function forwardPlan() {
      const onForwardSelected = vi.fn()
      renderList({ onForwardSelected })
      await screen.findByText('Plan')
      fireEvent.click(within(muteRow()).getByRole('checkbox'))
      fireEvent.click(screen.getByRole('button', { name: 'Forward as attachment' }))
      await waitFor(() => expect(onForwardSelected).toHaveBeenCalledTimes(1))
      return onForwardSelected.mock.calls[0][0]
    }

    it('takes every message, each named by its own subject', async () => {
      vi.mocked(listMessagesByUid).mockImplementation((_account, folder, uids) =>
        Promise.resolve({ uidValidity: 7, messages: uids.map((uid) => latest(uid, folder === 'Sent' ? 'Accepted: Plan' : 'Plan')) }),
      )

      expect(await forwardPlan()).toEqual({
        attachOriginals: [
          { ...ref('Sent', 4, 3), filename: 'Accepted: Plan.eml' },
          { ...ref('INBOX', 30), filename: 'Plan.eml' },
        ],
      })
      expect(listMessagesByUid).toHaveBeenCalledTimes(2)
    })

    it("uses the conversation's subject when the others can't be read", async () => {
      vi.spyOn(console, 'warn').mockImplementation(() => {})
      vi.mocked(listMessagesByUid).mockRejectedValue(new Error('offline'))

      expect(await forwardPlan()).toEqual({
        attachOriginals: [
          { ...ref('Sent', 4, 3), filename: 'Plan.eml' },
          { ...ref('INBOX', 30), filename: 'Plan.eml' },
        ],
      })
    })
  })

  it('M acts on the ticked conversations first, else the row asked for', async () => {
    mockedBulk.mockResolvedValue(allDone)
    const handle = renderList()
    await screen.findByText('Plan')

    let ran: boolean | undefined
    act(() => {
      ran = handle.current?.muteSelection()
    })
    expect(ran).toBe(false)

    act(() => {
      ran = handle.current?.rowAction('toggleMute', { folder: 'INBOX', uid: 30 })
    })
    expect(ran).toBe(true)
    await waitFor(() => expect(mockedBulk).toHaveBeenCalledWith('test', setFlags(['$Muted'], [])))
    await waitFor(() => expect(within(muteRow()).getByRole('img', { name: 'Muted' })).toBeInTheDocument())

    fireEvent.click(within(muteRow()).getByRole('checkbox'))
    act(() => {
      ran = handle.current?.muteSelection()
    })
    expect(ran).toBe(true)
    // Every ticked one is muted, so M unmutes.
    await waitFor(() => expect(mockedBulk).toHaveBeenLastCalledWith('test', setFlags([], ['$Muted'])))
  })

  it('puts the row back and says so when the server refuses', async () => {
    mockedBulk.mockRejectedValue(new Error('boom'))
    renderList()
    await screen.findByText('Plan')

    fireEvent.contextMenu(muteRow())
    await userEvent.click(await screen.findByRole('menuitem', { name: 'Mute' }))

    await waitFor(() => expect(mockedBulk).toHaveBeenCalledTimes(1))
    await waitFor(() => expect(within(muteRow()).queryByRole('img', { name: 'Muted' })).not.toBeInTheDocument())
    expect(screen.queryByRole('button', { name: 'Undo' })).not.toBeInTheDocument()
  })

  describe('in a folder that keeps no keywords', () => {
    const REASON = 'Not supported by this mail server'

    it('shows Mute on the row menu disabled, with the reason', async () => {
      renderList({ keywords: false })
      await screen.findByText('Plan')

      fireEvent.contextMenu(muteRow())
      const item = await screen.findByRole('menuitem', { name: /Mute/ })
      expect(item).toHaveAttribute('aria-disabled', 'true')
      expect(item).toHaveTextContent(REASON)
    })

    it('shows Mute in the selection bar disabled, and M sends nothing', async () => {
      const handle = renderList({ keywords: false })
      await screen.findByText('Plan')

      fireEvent.click(within(muteRow()).getByRole('checkbox'))
      const mute = screen.getByRole('button', { name: 'Mute' })
      expect(mute).toHaveAttribute('aria-disabled', 'true')
      expect(mute).toHaveAttribute('aria-description', REASON)
      fireEvent.click(mute)
      act(() => {
        handle.current?.muteSelection()
        handle.current?.rowAction('toggleMute', { folder: 'INBOX', uid: 30 })
      })

      await act(async () => {})
      expect(mockedBulk).not.toHaveBeenCalled()
    })
  })
})
