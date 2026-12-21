import { Radio } from "@base-ui/react/radio"
import { RadioGroup } from "@base-ui/react/radio-group"

import { cn } from "../lib/utils"
import { buttonVariants } from "./button"

/**
 * A few choices of which one holds (Failed / All, 1 / 7 / 30 days), as Base UI's radio group: one tab
 * stop, the arrow keys move the choice. The chosen one is a raised tile on the muted
 * track, so it stands out in both themes. `stack` lays the choices one under another on a phone, for
 * labels too long to sit side by side.
 */
export function Segmented<T extends string | number>({
  id,
  label,
  labelledBy,
  describedBy,
  invalid = false,
  value,
  options,
  onChange,
  disabled = false,
  stack = false,
  className,
}: {
  /** The group's id. */
  id?: string
  /** The group's name; or `labelledBy`, the id of a visible one. */
  label?: string
  labelledBy?: string
  /** The id of a line about the choice, such as its error. */
  describedBy?: string
  invalid?: boolean
  /** `null`: nothing chosen yet; the first option is then the tab stop. */
  value: T | null
  options: ReadonlyArray<{ value: T; label: string; disabled?: boolean }>
  onChange: (value: T) => void
  disabled?: boolean
  stack?: boolean
  className?: string
}) {
  return (
    <RadioGroup<T | null>
      id={id}
      aria-label={label}
      aria-labelledby={labelledBy}
      aria-describedby={describedBy}
      aria-invalid={invalid || undefined}
      disabled={disabled}
      value={value}
      onValueChange={(next) => {
        if (next !== null) onChange(next)
      }}
      className={cn(
        'inline-flex w-fit gap-0.5 rounded-lg bg-muted p-0.5',
        stack && 'max-sm:grid max-sm:w-full',
        className,
      )}
    >
      {options.map((option) => (
        <Radio.Root
          key={String(option.value)}
          value={option.value}
          disabled={option.disabled}
          nativeButton
          render={<button type="button" />}
          className={cn(
            buttonVariants({ variant: 'ghost', size: 'sm' }),
            'text-muted-foreground hover:text-foreground',
            stack && 'max-sm:justify-start',
            // The tile's edge holds 3:1 against the light track (foreground at half over muted, about
            // 4:1, mixed in oklab); the dark theme keeps its lighter tile and faint edge.
            'data-checked:bg-background data-checked:text-foreground data-checked:shadow-sm data-checked:ring-1 data-checked:ring-foreground/50 data-checked:hover:bg-background dark:data-checked:bg-foreground/15 dark:data-checked:ring-foreground/10 dark:data-checked:hover:bg-foreground/15',
          )}
        >
          {option.label}
        </Radio.Root>
      ))}
    </RadioGroup>
  )
}
