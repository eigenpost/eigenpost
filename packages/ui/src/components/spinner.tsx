import { useEffect, useState, type CSSProperties } from "react"
import { useT } from "@eigenpost/i18n"

import { cn } from "../lib/utils"

/**
 * Something is on its way: a quiet track with an arc turning on it, in the colour of the text around
 * it. Like a skeleton it waits before it shows (styles.css, "Loading"), so a quick wait shows
 * nothing. With an `aria-label` it is a status that says what is loading; without one it is only for
 * the eye (in a button whose own text says "Saving…").
 */
function Spinner({ className, ...props }: React.ComponentProps<"svg">) {
  const named = props["aria-label"] !== undefined
  return (
    <svg
      data-slot="spinner"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth={2}
      strokeLinecap="round"
      role={named ? "status" : undefined}
      aria-hidden={named ? undefined : true}
      className={cn("size-4 shrink-0", className)}
      {...props}
    >
      <circle cx="12" cy="12" r="9" opacity={0.2} />
      <path d="M12 3a9 9 0 0 1 9 9" />
    </svg>
  )
}

// The page's first waits in a row (index.html's spinner, the session's, the accounts') are one wait
// to the eye, so each carries on from when the run began: no second delay, no turn starting over.
// The run starts at the page's start, as index.html's spinner does.
let runStart = 0
let shown = 0
let lastGone: number | null = null
/** styles.css `--loading-delay` and the spinner's turn. */
const DELAY = 400
const TURN = 800

/** The whole window waiting for the app's first screen: a spinner in the middle, as index.html draws it. */
function PageSpinner() {
  const t = useT()
  const [style] = useState(() => {
    const now = performance.now()
    if (shown === 0 && lastGone !== null && now - lastGone > 100) runStart = now
    const since = now - runStart
    return {
      "--loading-delay": `${Math.max(0, DELAY - since)}ms`,
      "--spinner-phase": `${-(since % TURN)}ms`,
    } as CSSProperties
  })
  useEffect(() => {
    shown += 1
    return () => {
      shown -= 1
      lastGone = performance.now()
    }
  }, [])
  return (
    <div className="flex h-app items-center justify-center" role="status">
      <span className="sr-only">{t("common.loading")}</span>
      <Spinner className="size-6 text-muted-foreground" style={style} />
    </div>
  )
}

export { PageSpinner, Spinner }
