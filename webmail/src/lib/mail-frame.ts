/** The srcdoc each mail document came from. */
const madeFrom = new WeakMap<Document, string>()

/**
 * Calls `onDocument` with the frame's mail as soon as it is parsed, and again on `load`: that one
 * waits for every image, seconds with a slow sender. A frame reused for another mail still holds
 * the one before for a moment, which is skipped. Returns the cleanup.
 */
export function onMailDocument(frame: HTMLIFrameElement, srcDoc: string, onDocument: (doc: Document) => void): () => void {
  let raf = 0
  const handOver = () => {
    const doc = frame.contentDocument
    // The frame's first, empty document comes before the mail's.
    if (!doc || doc.URL !== 'about:srcdoc' || doc.readyState === 'loading' || doc.body === null) return false
    if ((madeFrom.get(doc) ?? srcDoc) !== srcDoc) return false
    madeFrom.set(doc, srcDoc)
    onDocument(doc)
    return true
  }
  const poll = () => {
    if (!handOver()) raf = requestAnimationFrame(poll)
  }
  const onLoad = () => {
    // Nothing left to wait for, unless this was the load of the document before.
    if (handOver()) cancelAnimationFrame(raf)
  }
  frame.addEventListener('load', onLoad)
  poll()
  return () => {
    cancelAnimationFrame(raf)
    frame.removeEventListener('load', onLoad)
  }
}
