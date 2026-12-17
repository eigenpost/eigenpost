import { cn } from "../lib/utils"

/** A placeholder in the shape of what it stands for. It waits, fades in and shines (styles.css,
 * "Loading"), so a quick load never shows it. */
function Skeleton({ className, ...props }: React.ComponentProps<"div">) {
  return (
    <div
      data-slot="skeleton"
      className={cn("rounded-md bg-muted", className)}
      {...props}
    />
  )
}

export { Skeleton }
