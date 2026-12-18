import { act, fireEvent, render as rtlRender, screen, within, type RenderOptions } from '@testing-library/react'
import { createRef, StrictMode, type ReactNode, type Ref } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { MessageList, type MessageListHandle } from '@/components/message-list'
import { NotifyProvider } from '@eigenpost/ui/components/notice-host'
import { MemoryRouter } from 'react-router'
import type { MessageListResponse, MessageSummary, SearchResult } from '@eigenpost/api/types'

// A small page and confirm threshold (rather than the real 50 and 20) so full pages and large
// actions need only a few rows.
vi.mock('./types', async (importOriginal) => ({
  ...(await importOriginal<typeof import('./types')>()),
  PAGE_SIZE: 5,
  LARGE_BULK_ACTION_THRESHOLD: 3,
}))

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return { ...actual, listMessages: vi.fn(), fetchPreviews: vi.fn(), searchMessages: vi.fn() }
})

import { fetchPreviews, listMessages, searchMessages } from '@/lib/api'

const mockedListMessages = vi.mocked(listMessages)
const mockedFetchPreviews = vi.mocked(fetchPreviews)
const mockedSearchMessages = vi.mocked(searchMessages)

/** The app's router (the search lives in the URL) and its bottom-message slot. */
function Providers({ children }: { children: ReactNode }) {
  return (
    <MemoryRouter>
      <NotifyProvider>{children}</NotifyProvider>
    </MemoryRouter>
  )
}

/** The list reports results through the bottom message. */
function render(ui: ReactNode, options?: RenderOptions) {
  return rtlRender(ui, { wrapper: Providers, ...options })
}

const BASE = Date.UTC(2026, 6, 1)

/** A row without its preview yet, as `listMessages(..., { deferPreviews: true })` returns it. */
function row(uid: number): MessageSummary {
  return {
    uid,
    envelope: {
      from: [{ name: '', mailbox: 'alice', host: 'example.com', email: 'alice@example.com' }],
      to: [{ name: '', mailbox: 'bob', host: 'example.com', email: 'bob@example.com' }],
      subject: `Subject ${uid}`,
      date: new Date(BASE + uid * 60_000).toISOString(),
    },
    flags: ['\\Seen'],
    size: 100,
    snippet: '',
    hasAttachments: false,
    previewPending: true,
  }
}

/** A page of `count` rows, newest first, from `top` down. */
function page(top: number, count: number): MessageListResponse {
  return { messages: Array.from({ length: count }, (_, i) => row(top - i)), uidValidity: 7 }
}

function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (reason: unknown) => void
  const promise = new Promise<T>((res, rej) => {
    resolve = res
    reject = rej
  })
  return { promise, resolve, reject }
}

class FakeIntersectionObserver {
  static instances: FakeIntersectionObserver[] = []
  callback: IntersectionObserverCallback
  options: IntersectionObserverInit | undefined
  targets: Element[] = []
  disconnected = false
  constructor(callback: IntersectionObserverCallback, options?: IntersectionObserverInit) {
    this.callback = callback
    this.options = options
    FakeIntersectionObserver.instances.push(this)
  }
  observe = (target: Element) => {
    this.targets.push(target)
  }
  unobserve = vi.fn()
  disconnect = () => {
    this.disconnected = true
  }
  takeRecords = () => []
  root = null
  rootMargin = ''
  thresholds: number[] = []
}

/** The observer watching the sentinel now on screen. */
function liveObserver(): FakeIntersectionObserver | undefined {
  return FakeIntersectionObserver.instances.findLast(
    (o) => !o.disconnected && o.targets.some((t) => t.isConnected),
  )
}

/** The sentinel scrolls within reach. */
function reachEnd() {
  const observer = liveObserver()
  if (!observer) throw new Error('no load-more sentinel is observed')
  act(() => {
    observer.callback([{ isIntersecting: true } as IntersectionObserverEntry], observer as unknown as IntersectionObserver)
  })
}

function renderList() {
  return render(<MessageList accountId="acc" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />)
}

describe('MessageListBody (scroll component)', () => {
  beforeEach(() => {
    mockedListMessages.mockReset()
    mockedFetchPreviews.mockReset()
    mockedFetchPreviews.mockResolvedValue({})
    FakeIntersectionObserver.instances = []
    vi.stubGlobal('IntersectionObserver', FakeIntersectionObserver)
  })
  afterEach(() => {
    vi.unstubAllGlobals()
    vi.restoreAllMocks()
  })

  it('keeps loaded rows and shows Retry when a later page fails; Retry loads that page', async () => {
    const first = page(200, 5)
    mockedListMessages.mockResolvedValueOnce(first).mockRejectedValueOnce(new Error('boom'))
    renderList()
    await screen.findByText('Subject 200')

    reachEnd()

    const retryRow = (await screen.findByText("Couldn't load more")).parentElement as HTMLElement
    const retry = within(retryRow).getByRole('button', { name: 'Retry' })
    expect(screen.getByText('Subject 200')).toBeInTheDocument()
    expect(screen.getByText('Subject 196')).toBeInTheDocument()

    mockedListMessages.mockResolvedValueOnce(page(195, 10))
    fireEvent.click(retry)

    await screen.findByText('Subject 186')
    expect(screen.getByText('Subject 200')).toBeInTheDocument()
    expect(screen.queryByText('Retry')).not.toBeInTheDocument()
    expect(mockedListMessages).toHaveBeenCalledTimes(3)
    const cursor = { limit: 5, before: 196, beforeDate: first.messages[4].envelope.date, deferPreviews: true }
    expect(mockedListMessages.mock.calls[1][2]).toEqual(cursor)
    expect(mockedListMessages.mock.calls[2][2]).toEqual(cursor)
  })

  it('has only one page request in flight however often the sentinel fires', async () => {
    const next = deferred<MessageListResponse>()
    mockedListMessages.mockResolvedValueOnce(page(200, 5)).mockReturnValueOnce(next.promise)
    renderList()
    await screen.findByText('Subject 200')

    reachEnd()
    reachEnd()
    reachEnd()

    expect(mockedListMessages).toHaveBeenCalledTimes(2)
    await act(async () => next.resolve(page(150, 5)))
    expect(screen.getByText('Subject 146')).toBeInTheDocument()
    expect(mockedListMessages).toHaveBeenCalledTimes(2)
  })

  it("lands page 1's previews after page 2 has loaded", async () => {
    const firstPreviews = deferred<Record<number, string>>()
    mockedFetchPreviews.mockReturnValueOnce(firstPreviews.promise).mockResolvedValueOnce({ 150: 'second page text' })
    mockedListMessages.mockResolvedValueOnce(page(200, 5)).mockResolvedValueOnce(page(150, 5))
    renderList()
    await screen.findByText('Subject 200')

    reachEnd()
    await screen.findByText('second page text')

    await act(async () => firstPreviews.resolve({ 200: 'first page text' }))
    expect(screen.getByText('first page text')).toBeInTheDocument()
    expect(screen.getByText('second page text')).toBeInTheDocument()
  })

  it('roots the load-more observer on the scroll viewport with a 600px margin', async () => {
    mockedListMessages.mockResolvedValueOnce(page(200, 5))
    renderList()
    await screen.findByText('Subject 200')

    const observer = liveObserver()
    const viewport = document.querySelector('[data-slot="scroll-area-viewport"]')
    expect(viewport).not.toBeNull()
    expect(observer?.options?.root).toBe(viewport)
    expect(observer?.options?.rootMargin).toBe('600px')
  })

  it('ArrowDown moves focus to the next row, scrolling only the list (never the page)', async () => {
    const scrollIntoView = vi.spyOn(Element.prototype, 'scrollIntoView')
    mockedListMessages.mockResolvedValueOnce(page(200, 3))
    renderList()
    const first = (await screen.findByText('Subject 200')).closest('button') as HTMLButtonElement
    const second = screen.getByText('Subject 199').closest('button') as HTMLButtonElement
    first.focus()

    fireEvent.keyDown(first, { key: 'ArrowDown' })

    expect(document.activeElement).toBe(second)
    expect(second).toHaveAttribute('tabindex', '0')
    // The whole row is brought into the list's viewport by its own scrollTop.
    expect(scrollIntoView).not.toHaveBeenCalled()
  })

  it('names attachments on the row without opening or saving them there', async () => {
    const withFile: MessageSummary = {
      ...row(200),
      hasAttachments: true,
      attachments: [{ path: '2', type: 'application/x-msdownload', size: 10, filename: 'setup.exe', role: 'attachment' }],
    }
    mockedListMessages.mockResolvedValueOnce({ messages: [withFile], uidValidity: 7 })
    renderList()

    expect(await screen.findByText('setup.exe')).toBeInTheDocument()
    // Only the row's own button: a click on the name opens the message.
    expect(screen.queryByRole('button', { name: /setup\.exe/ })).toBeNull()
  })
})

describe.each([
  ['', (ui: ReactNode) => ui],
  [' (StrictMode)', (ui: ReactNode) => <StrictMode>{ui}</StrictMode>],
])('MessageList folder switches%s', (_label, wrap) => {
  beforeEach(() => {
    mockedListMessages.mockReset()
    mockedFetchPreviews.mockReset()
    mockedFetchPreviews.mockResolvedValue({})
    FakeIntersectionObserver.instances = []
    vi.stubGlobal('IntersectionObserver', FakeIntersectionObserver)
  })
  afterEach(() => {
    vi.unstubAllGlobals()
    vi.restoreAllMocks()
  })

  function list(folder: string | null) {
    return wrap(<MessageList accountId="acc" folder={folder} selectedKey={null} onSelectMessage={vi.fn()} />)
  }

  it('shows the rows of a folder chosen after mounting', async () => {
    mockedListMessages.mockResolvedValue(page(200, 5))
    const { rerender } = render(list(null))
    rerender(list('INBOX'))

    await screen.findByText('Subject 200')
    expect(screen.getByText('Subject 196')).toBeInTheDocument()
    expect(mockedFetchPreviews).toHaveBeenCalledWith('acc', 'INBOX', [200, 199, 198, 197, 196])
  })

  it("shows only the new folder's rows when switched while a page is in flight", async () => {
    const inbox = deferred<MessageListResponse>()
    const sent = deferred<MessageListResponse>()
    mockedListMessages.mockImplementation((_account, folder) => (folder === 'INBOX' ? inbox.promise : sent.promise))
    const { rerender } = render(list('INBOX'))
    rerender(list('Sent'))

    await act(async () => inbox.resolve(page(200, 3)))
    expect(screen.queryByText('Subject 200')).not.toBeInTheDocument()

    await act(async () => sent.resolve(page(500, 3)))
    await screen.findByText('Subject 500')
    expect(screen.queryByText('Subject 200')).not.toBeInTheDocument()
    expect(mockedFetchPreviews).toHaveBeenCalledTimes(1)
    expect(mockedFetchPreviews).toHaveBeenCalledWith('acc', 'Sent', [500, 499, 498])
  })
})

describe('MessageList with filters in the address', () => {
  beforeEach(() => {
    mockedListMessages.mockReset()
    mockedListMessages.mockResolvedValue(page(200, 3))
    mockedFetchPreviews.mockReset()
    mockedFetchPreviews.mockResolvedValue({})
    mockedSearchMessages.mockReset()
    FakeIntersectionObserver.instances = []
    vi.stubGlobal('IntersectionObserver', FakeIntersectionObserver)
  })
  afterEach(() => {
    vi.unstubAllGlobals()
    vi.restoreAllMocks()
  })

  function result(uid: number): SearchResult {
    return { folder: 'INBOX', uidValidity: 7, message: { ...row(uid), previewPending: false } }
  }

  function renderAt(address: string, ref?: Ref<MessageListHandle>) {
    return rtlRender(<MessageList ref={ref} accountId="acc" folder="INBOX" selectedKey={null} onSelectMessage={vi.fn()} />, {
      wrapper: ({ children }: { children: ReactNode }) => (
        <MemoryRouter initialEntries={[address]}>
          <NotifyProvider>{children}</NotifyProvider>
        </MemoryRouter>
      ),
    })
  }

  it('opens the results with their count', async () => {
    mockedSearchMessages.mockResolvedValue({ results: [result(90), result(80)] })
    renderAt('/mail/INBOX?unread=1')

    await screen.findByText('Subject 90')
    expect(screen.getByRole('status', { name: '' })).toHaveTextContent('2 messages')
    expect(mockedSearchMessages).toHaveBeenCalledWith('acc', {
      q: '',
      scope: 'folder',
      folder: 'INBOX',
      filters: { unread: true },
    })
  })

  it('names the filters the server could not apply, the date once', async () => {
    mockedSearchMessages.mockResolvedValue({ results: [result(90)], skipped: ['attachments', 'since', 'until'] })
    renderAt('/mail/INBOX?att=1&since=2026-11-20&until=2026-11-27')

    await screen.findByText('Subject 90')
    expect(screen.getByText("Couldn't apply: Has attachments and Date")).toBeInTheDocument()
  })

  it('says nothing matches, without a Clear of its own', async () => {
    mockedSearchMessages.mockResolvedValue({ results: [] })
    renderAt('/mail/INBOX?flagged=1')

    expect(await screen.findByText('No messages match')).toBeInTheDocument()
    // The chips' Clear is the only one.
    expect(screen.getAllByRole('button', { name: 'Clear filters' })).toHaveLength(1)
    expect(screen.queryByRole('button', { name: 'Clear' })).not.toBeInTheDocument()
  })

  it('opens the panel from its handle', async () => {
    mockedSearchMessages.mockResolvedValue({ results: [] })
    const ref = createRef<MessageListHandle>()
    renderAt('/mail/INBOX', ref)
    await screen.findByText('Subject 200')

    act(() => ref.current?.openFilters())

    expect(await screen.findByRole('dialog', { name: 'Filters' })).toBeInTheDocument()
  })
})
