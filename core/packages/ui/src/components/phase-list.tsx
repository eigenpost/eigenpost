import { CircleCheckIcon, CircleIcon } from "lucide-react"

import { cn } from "../lib/utils"
import { Spinner } from "./spinner"

/**
 * Work that goes through a few phases by itself: those done checked, the current one turning, or stopped
 * where it failed. `spokenDone` is what a screen reader says for a done one.
 */
export function PhaseList({
  phases,
  current,
  stopped = false,
  spokenDone,
}: {
  phases: readonly string[]
  current: number
  stopped?: boolean
  spokenDone: (phase: string) => string
}) {
  return (
    <ol className="flex flex-col gap-3">
      {phases.map((phase, index) => (
        <li
          key={phase}
          aria-current={index === current ? "step" : undefined}
          className={cn("flex items-center gap-3 text-sm", index > current && "text-muted-foreground")}
        >
          {index < current ? (
            <CircleCheckIcon aria-hidden="true" className="size-4 shrink-0 text-success" />
          ) : index === current && !stopped ? (
            <Spinner />
          ) : (
            <CircleIcon aria-hidden="true" className="size-4 shrink-0 text-foreground/25" />
          )}
          {index < current ? (
            <>
              <span aria-hidden="true">{phase}</span>
              <span className="sr-only">{spokenDone(phase)}</span>
            </>
          ) : (
            phase
          )}
        </li>
      ))}
    </ol>
  )
}
