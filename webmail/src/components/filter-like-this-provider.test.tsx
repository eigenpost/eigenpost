import { render, renderHook, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useBlockSenderAction, useFilterLikeThisAction } from '@/components/filter-like-this-action'
import { FilterLikeThisProvider } from '@/components/filter-like-this-provider'
import { AppConnectionContext, type AppConnectionValue } from '@/context/connection-context'
import { useFilterLikeThis } from '@/context/filter-like-this-context'
import type { FiltersResponse, Folder, Rule } from '@eigenpost/api/types'
import { NotifyContext } from '@eigenpost/ui/lib/notify'
import type { UseFoldersResult } from '@/hooks/use-folders'

vi.mock('@/hooks/use-folders', () => ({
  useFolders: vi.fn(),
}))

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return {
    ...actual,
    getFilters: vi.fn(),
    putFilters: vi.fn(),
  }
})

import { useFolders } from '@/hooks/use-folders'
import { ApiError, getFilters, putFilters } from '@/lib/api'

function folder(name: string): Folder {
  return { name, delimiter: '/', attributes: [], uidValidity: 1, exists: 0, unseen: 0, uidNext: 0 }
}

function rule(id: string): Rule {
  return {
    id,
    name: '',
    on: true,
    match: 'all',
    conditions: [{ field: 'subject', op: 'contains', value: id }],
    actions: [{ type: 'flag' }],
  }
}

function response(rules: Rule[]): FiltersResponse {
  return { rules, extensions: { mailbox: true, imap4flags: true, copy: true }, active: true, otherActive: null }
}

const offline: AppConnectionValue = {
  offline: true,
  eigenpostDown: false,
  mailDown: false,
  setEigenpostDown: () => {},
  setMailDown: () => {},
}

/** A message's More menu entry, as a plain button. */
function Message({ email }: { email: string }) {
  const action = useFilterLikeThisAction({ email })
  if (action === null || action.kind !== 'command') return null
  return (
    <button type="button" aria-description={action.unavailableReason} onClick={action.onSelect}>
      {action.label}
    </button>
  )
}

function renderScreen(email = 'alice@example.com') {
  return render(
    <FilterLikeThisProvider accountId="test">
      <Message email={email} />
    </FilterLikeThisProvider>,
  )
}

async function openForm(user: ReturnType<typeof userEvent.setup>) {
  await user.click(screen.getByRole('button', { name: 'Filter mail like this' }))
  return screen.findByRole('dialog', { name: 'New filter' })
}

/** Gives the new rule an action, so it can be saved. */
async function addFlag(user: ReturnType<typeof userEvent.setup>, dialog: HTMLElement) {
  await user.click(within(dialog).getByRole('button', { name: 'Add action' }))
  await user.click(within(dialog).getByRole('combobox', { name: 'Action' }))
  await user.click(await screen.findByRole('option', { name: 'Flag' }))
}

describe('Filter mail like this', () => {
  beforeEach(() => {
    vi.mocked(getFilters).mockReset()
    vi.mocked(putFilters).mockReset()
    vi.mocked(useFolders).mockReturnValue({ data: [folder('INBOX'), folder('News')] } as UseFoldersResult)
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  describe('the action', () => {
    it('is not offered outside a mail screen or without a sender address', () => {
      expect(renderHook(() => useFilterLikeThisAction({ email: 'alice@example.com' })).result.current).toBeNull()

      const wrapper = ({ children }: { children: ReactNode }) => (
        <FilterLikeThisProvider accountId="test">{children}</FilterLikeThisProvider>
      )
      expect(renderHook(() => useFilterLikeThisAction({ email: '  ' }), { wrapper }).result.current).toBeNull()
      expect(renderHook(() => useFilterLikeThisAction(null), { wrapper }).result.current).toBeNull()
    })

    it('is unavailable as Offline while offline', () => {
      const wrapper = ({ children }: { children: ReactNode }) => (
        <AppConnectionContext value={offline}>
          <FilterLikeThisProvider accountId="test">{children}</FilterLikeThisProvider>
        </AppConnectionContext>
      )
      const { result } = renderHook(() => useFilterLikeThisAction({ email: 'alice@example.com' }), { wrapper })

      expect(result.current?.unavailableReason).toBe('Offline')
    })

    it('is available online, and asks nothing until it is used', () => {
      renderScreen()

      expect(screen.getByRole('button', { name: 'Filter mail like this' })).not.toHaveAttribute('aria-description')
      expect(getFilters).not.toHaveBeenCalled()
    })
  })

  it('opens a new filter for mail from the sender', async () => {
    const user = userEvent.setup()
    vi.mocked(getFilters).mockResolvedValue(response([]))
    renderScreen(' alice@example.com ')

    const dialog = await openForm(user)

    expect(within(dialog).getByRole('textbox', { name: 'Value' })).toHaveValue('alice@example.com')
    expect(within(dialog).getByRole('combobox', { name: 'Field' })).toHaveTextContent('From')
    expect(within(dialog).getByRole('combobox', { name: 'Comparison' })).toHaveTextContent('is')
    expect(within(dialog).queryAllByRole('combobox', { name: 'Action' })).toHaveLength(0)
    expect(getFilters).toHaveBeenCalledWith('test', undefined, expect.any(AbortSignal))
  })

  it('saves the new rule after the rules read when the form opened', async () => {
    const user = userEvent.setup()
    const a = rule('a')
    const b = rule('b')
    vi.mocked(getFilters).mockResolvedValueOnce(response([a])).mockResolvedValueOnce(response([a, b]))
    vi.mocked(putFilters).mockImplementation((_id, rules) => Promise.resolve(response(rules)))
    renderScreen()

    // Opened once and closed; a rule is added elsewhere before it opens again.
    let dialog = await openForm(user)
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())

    dialog = await openForm(user)
    await waitFor(() => expect(getFilters).toHaveBeenCalledTimes(2))
    await addFlag(user, dialog)
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))

    await waitFor(() =>
      expect(putFilters).toHaveBeenCalledWith('test', [
        a,
        b,
        expect.objectContaining({
          conditions: [{ field: 'from', op: 'is', value: 'alice@example.com' }],
          actions: [{ type: 'flag' }],
        }),
      ], undefined),
    )
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
  })

  it('says the account has no filters when saving where none are set up', async () => {
    const user = userEvent.setup()
    vi.mocked(getFilters).mockRejectedValue(new ApiError({ status: 404, code: 'sieve_not_configured', message: 'no sieve' }))
    renderScreen()

    const dialog = await openForm(user)
    await waitFor(() => expect(getFilters).toHaveBeenCalled())
    await addFlag(user, dialog)
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))

    expect(await within(dialog).findByText('This account has no filters')).toBeInTheDocument()
    expect(putFilters).not.toHaveBeenCalled()
  })
})

describe('Block sender', () => {
  const notify = vi.fn()

  /** Block sender, as a message's menu offers it. */
  function Block({ email }: { email: string }) {
    const action = useBlockSenderAction({ email })
    if (action === null || action.kind !== 'command') return null
    return (
      <button type="button" onClick={action.onSelect}>
        {action.label}
      </button>
    )
  }

  async function block(email = 'alice@example.com') {
    render(
      <NotifyContext value={notify}>
        <FilterLikeThisProvider accountId="test">
          <Block email={email} />
        </FilterLikeThisProvider>
      </NotifyContext>,
    )
    await userEvent.setup().click(screen.getByRole('button', { name: 'Block sender' }))
  }

  beforeEach(() => {
    notify.mockReset()
    vi.mocked(getFilters).mockReset()
    vi.mocked(putFilters).mockReset()
  })

  it('adds a rule sending the sender to Trash, with Undo taking it out again', async () => {
    const a = rule('a')
    vi.mocked(getFilters).mockResolvedValue(response([a]))
    vi.mocked(putFilters).mockResolvedValue(response([]))
    await block()

    await waitFor(() => expect(notify).toHaveBeenCalledWith(expect.objectContaining({ tone: 'success', text: 'Blocked alice@example.com' })))
    const added = expect.objectContaining({ on: true, conditions: [{ field: 'from', op: 'is', value: 'alice@example.com' }], actions: [{ type: 'delete' }] })
    expect(putFilters).toHaveBeenCalledWith('test', [a, added])

    vi.mocked(getFilters).mockResolvedValue(response([a, { ...rule('b'), conditions: [{ field: 'from', op: 'is', value: 'alice@example.com' }], actions: [{ type: 'delete' }] }]))
    notify.mock.calls[0][0].action.onAction()
    await waitFor(() => expect(putFilters).toHaveBeenLastCalledWith('test', [a]))
  })

  it('says so when a rule already blocks the sender', async () => {
    vi.mocked(getFilters).mockResolvedValue(
      response([{ ...rule('x'), conditions: [{ field: 'from', op: 'contains', value: 'Alice@Example.com' }], actions: [{ type: 'delete' }] }]),
    )
    await block()

    await waitFor(() => expect(notify).toHaveBeenCalledWith(expect.objectContaining({ text: 'alice@example.com is already blocked' })))
    expect(putFilters).not.toHaveBeenCalled()
  })

  it('blocks several senders in one change, skipping one already blocked, and Undo takes them all back', async () => {
    const blocked = { ...rule('x'), conditions: [{ field: 'from' as const, op: 'is' as const, value: 'carol@example.com' }], actions: [{ type: 'delete' as const }] }
    vi.mocked(getFilters).mockResolvedValue(response([blocked]))
    vi.mocked(putFilters).mockResolvedValue(response([]))
    const { result } = renderHook(() => useFilterLikeThis(), {
      wrapper: ({ children }: { children: ReactNode }) => (
        <NotifyContext value={notify}>
          <FilterLikeThisProvider accountId="test">{children}</FilterLikeThisProvider>
        </NotifyContext>
      ),
    })
    result.current?.block([{ email: 'Alice@example.com' }, { email: 'bob@example.com' }, { email: 'alice@example.com' }, { email: 'carol@example.com' }])

    await waitFor(() => expect(putFilters).toHaveBeenCalledTimes(1))
    const blocks = (value: string) => expect.objectContaining({ conditions: [{ field: 'from', op: 'is', value }], actions: [{ type: 'delete' }] })
    expect(putFilters).toHaveBeenCalledWith('test', [blocked, blocks('alice@example.com'), blocks('bob@example.com')])
    await waitFor(() => expect(notify).toHaveBeenCalledWith(expect.objectContaining({ tone: 'success', text: 'Blocked alice@example.com and bob@example.com' })))

    vi.mocked(getFilters).mockResolvedValue(response([blocked, { ...blocked, id: 'a', conditions: [{ field: 'from', op: 'is', value: 'alice@example.com' }] }, { ...blocked, id: 'b', conditions: [{ field: 'from', op: 'is', value: 'bob@example.com' }] }]))
    notify.mock.calls[0][0].action.onAction()
    await waitFor(() => expect(putFilters).toHaveBeenLastCalledWith('test', [blocked]))
  })

  it('matches by containing the address where the provider cannot match it whole', async () => {
    vi.mocked(getFilters).mockResolvedValue({ ...response([]), unavailable: { 'from.is': 'google' } })
    vi.mocked(putFilters).mockResolvedValue(response([]))
    await block()

    await waitFor(() =>
      expect(putFilters).toHaveBeenCalledWith('test', [
        expect.objectContaining({ conditions: [{ field: 'from', op: 'contains', value: 'alice@example.com' }] }),
      ]),
    )
  })
})
