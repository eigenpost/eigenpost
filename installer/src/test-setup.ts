import '@testing-library/jest-dom/vitest'
import { cleanup, configure } from '@testing-library/react'
import { afterAll, afterEach } from 'vitest'
// Setup's phrases, as its pages have them from its start.
import '@/i18n'

// A loaded machine can take over the default 1 s to show a view's first element.
configure({ asyncUtilTimeout: 5000 })

// No test talks to a server. A request a test didn't mock reaches this stand-in for fetch, which
// refuses it; the component's own catch usually swallows that, so the check after each test (it runs
// after the cleanup below, hooks running in reverse) is what fails it. A test that mocks fetch itself
// (vi.stubGlobal, vi.spyOn) replaces this for its run and puts it back when it restores its mocks.
const unmockedRequests: string[] = []

function describeRequest(input: RequestInfo | URL, init?: RequestInit): string {
  if (input instanceof Request) return `${input.method} ${input.url}`
  return `${init?.method ?? 'GET'} ${String(input)}`
}

globalThis.fetch = (input: RequestInfo | URL, init?: RequestInit) => {
  const request = describeRequest(input, init)
  unmockedRequests.push(request)
  return Promise.reject(new Error(`unmocked request: ${request} — mock it in this test`))
}

function failOnUnmockedRequests() {
  if (unmockedRequests.length === 0) return
  const requests = unmockedRequests.splice(0)
  throw new Error(`unmocked requests, mock them in this test:\n  ${requests.join('\n  ')}`)
}

afterEach(failOnUnmockedRequests)
// One the last test leaves running still fails the file.
afterAll(failOnUnmockedRequests)

afterEach(() => {
  cleanup()
})

// jsdom doesn't implement matchMedia (the sidebar asks whether the screen is a phone's).
if (typeof window !== 'undefined' && !window.matchMedia) {
  window.matchMedia = (query: string) => ({
    matches: false,
    media: query,
    onchange: null,
    addListener: () => {},
    removeListener: () => {},
    addEventListener: () => {},
    removeEventListener: () => {},
    dispatchEvent: () => false,
  }) as unknown as MediaQueryList
}
