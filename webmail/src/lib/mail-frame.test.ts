/** The app acts on a mail once its text is there, never waiting for a slow sender's images. */
import { afterEach, describe, expect, it, vi } from 'vitest'
import { onMailDocument } from '@/lib/mail-frame'

const frames: HTMLIFrameElement[] = []

afterEach(() => {
  for (const frame of frames.splice(0)) frame.remove()
})

function newFrame(): HTMLIFrameElement {
  const frame = document.createElement('iframe')
  document.body.appendChild(frame)
  frames.push(frame)
  return frame
}

/** Puts a mail in the frame as the browser does for `srcdoc`, which jsdom doesn't load. */
function showMail(frame: HTMLIFrameElement, readyState: DocumentReadyState): Document {
  const doc = document.implementation.createHTMLDocument()
  Object.defineProperty(doc, 'URL', { get: () => 'about:srcdoc' })
  Object.defineProperty(doc, 'readyState', { get: () => readyState })
  Object.defineProperty(frame, 'contentDocument', { configurable: true, get: () => doc })
  return doc
}

describe('onMailDocument', () => {
  it('hands the mail over while its images still load, and again once they are there', async () => {
    const frame = newFrame()
    const onDocument = vi.fn()
    const stop = onMailDocument(frame, 'mail', onDocument)
    expect(onDocument).not.toHaveBeenCalled()

    const doc = showMail(frame, 'interactive')
    await vi.waitFor(() => expect(onDocument).toHaveBeenCalledExactlyOnceWith(doc))

    frame.dispatchEvent(new Event('load'))
    expect(onDocument).toHaveBeenCalledTimes(2)
    stop()
    frame.dispatchEvent(new Event('load'))
    expect(onDocument).toHaveBeenCalledTimes(2)
  })

  it("doesn't take the mail before for the new one in a reused frame", async () => {
    const frame = newFrame()
    const first = vi.fn()
    const stopFirst = onMailDocument(frame, 'first', first)
    showMail(frame, 'complete')
    await vi.waitFor(() => expect(first).toHaveBeenCalled())
    stopFirst()

    // The frame still holds the first mail for a moment.
    const second = vi.fn()
    const stop = onMailDocument(frame, 'second', second)
    frame.dispatchEvent(new Event('load'))
    expect(second).not.toHaveBeenCalled()

    const doc = showMail(frame, 'interactive')
    await vi.waitFor(() => expect(second).toHaveBeenCalledExactlyOnceWith(doc))
    stop()
  })
})
