/**
 * The message list while its first rows are on their way: rows drawn as `row.tsx` draws a message
 * (the avatar or the checkbox's room, the sender and the date, the subject, the preview line when it
 * is on), as many as fill the pane. Like every skeleton it shows only when the wait is a real one.
 */
import { useLayoutEffect, useRef, useState } from 'react'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { usePreference } from '@/hooks/use-preference'

// Text-like widths, varied so the column doesn't read as a grid of equal bars.
const SENDER = ['w-2/5', 'w-1/2', 'w-1/3', 'w-5/12', 'w-1/4', 'w-7/12']
const SUBJECT = ['w-3/4', 'w-3/5', 'w-5/6', 'w-2/3', 'w-1/2', 'w-4/5']
const PREVIEW = ['w-11/12', 'w-4/5', 'w-full', 'w-3/4', 'w-5/6', 'w-2/3']

export function ListSkeleton({ label }: { label: string }) {
  const senderPictures = usePreference('senderPictures')
  const previewLine = usePreference('previewLine')
  const ref = useRef<HTMLDivElement>(null)
  // Enough rows for the pane's height, measured once: one row is drawn and measured, then the rest.
  const [fill, setFill] = useState<{ rows: number; height?: number }>({ rows: 1 })

  useLayoutEffect(() => {
    const el = ref.current
    const row = el?.querySelector('[data-skeleton-row]')
    const pane = el?.closest('[data-slot=scroll-area-viewport]')
    if (!el || !row || !pane) return
    const height = pane.getBoundingClientRect().bottom - el.getBoundingClientRect().top
    const rowHeight = row.getBoundingClientRect().height
    // A pane not laid out yet (or a test's): a screenful's worth.
    if (height <= 0 || rowHeight <= 0) setFill({ rows: 12 })
    else setFill({ rows: Math.ceil(height / rowHeight), height })
  }, [])

  return (
    <div ref={ref} role="status" className="flex flex-col overflow-hidden" style={{ height: fill.height }}>
      <span className="sr-only">{label}</span>
      {Array.from({ length: fill.rows }, (_, i) => (
        <div key={i} data-skeleton-row="" className="flex shrink-0 items-start gap-2 px-2 py-2 compact:py-1">
          {senderPictures ? (
            <Skeleton className="size-8 shrink-0 rounded-full" />
          ) : (
            // The checkbox's room, which a row keeps while it is hidden.
            <span className="h-5 w-6 shrink-0 pointer-coarse:hidden" />
          )}
          <div className="flex min-w-0 flex-1 flex-col gap-0.5 compact:gap-0">
            <div className="flex h-5 items-center gap-3">
              <Skeleton className={`h-3 ${SENDER[i % SENDER.length]}`} />
              <Skeleton className="ms-auto h-2.5 w-10 shrink-0" />
            </div>
            <div className="flex h-5 items-center">
              <Skeleton className={`h-3 ${SUBJECT[i % SUBJECT.length]}`} />
            </div>
            {previewLine && (
              <div className="flex h-4 items-center">
                <Skeleton className={`h-2.5 ${PREVIEW[i % PREVIEW.length]}`} />
              </div>
            )}
          </div>
        </div>
      ))}
    </div>
  )
}
