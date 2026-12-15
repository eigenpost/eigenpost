/**
 * What the administration pages share: the page frame and heading, loading rows, a failed load (where
 * `404 not_found` reads as there being no mail server to manage rather than as a failure), state
 * badges, the one way to fold something away, copying, the confirmations, and a searchable select.
 */
import { useId, useState, type FormEvent, type ReactNode } from 'react'
import { Combobox as ComboboxPrimitive } from '@base-ui/react/combobox'
import { Radio } from '@base-ui/react/radio'
import { RadioGroup } from '@base-ui/react/radio-group'
import { ChevronRightIcon, ChevronsUpDownIcon, CopyIcon } from 'lucide-react'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@eigenpost/ui/components/alert-dialog'
import { Button, buttonVariants } from '@eigenpost/ui/components/button'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@eigenpost/ui/components/collapsible'
import {
  Combobox,
  ComboboxContent,
  ComboboxEmpty,
  ComboboxInput,
  ComboboxItem,
  ComboboxList,
} from '@eigenpost/ui/components/combobox'
import { Dialog, DialogClose, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@eigenpost/ui/components/dialog'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { Notice } from '@eigenpost/ui/components/notice'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { useCopyText } from '@eigenpost/ui/hooks/use-copy-text'
import { cn } from '@eigenpost/ui/lib/utils'
import { formatFullDate, formatMessageDate } from '@eigenpost/i18n/format-date'
import { adminErrorText, isMailServerDown, isNoServer } from '@/use-admin'
import { formatAge } from '@/format'
import { formatCount } from '@eigenpost/i18n/format-number'
import { useT, type TranslationKey } from '@/i18n'
import { FRAME } from '@/frame'

/**
 * A page's frame. Lists take the room the screen has (up to a wide limit), forms keep a reading width;
 * every page of a kind is as wide as the others.
 */
export function Page({ width, children }: { width: 'wide' | 'form'; children: ReactNode }) {
  return <div className={cn('flex w-full flex-col gap-8', width === 'wide' ? 'max-w-screen-2xl' : 'max-w-3xl')}>{children}</div>
}

/*
 * One heading scale on every page, largest first: the page's title (its name in the sidebar, word for
 * word), a section's heading, a field's label (the form components' own), and read-only facts as quiet
 * label and value rows (`Facts`), never dressed as a field's label.
 */

/**
 * The page's heading, with a count or state badges beside it, what the page is for (or the thing's name)
 * under it, and the page's own controls at the end. `tools` (a ⋯ menu, previous and next) stay on the
 * title's line at every width; the controls then take the row under it on a phone.
 */
export function PageHeader({
  title,
  count,
  badges,
  lead,
  tools,
  children,
}: {
  title: string
  count?: number
  badges?: ReactNode
  lead?: ReactNode
  tools?: ReactNode
  children?: ReactNode
}) {
  const heading = (
    <div className="flex min-w-0 flex-col gap-1.5">
      <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1.5">
        <h1 className="flex min-w-0 items-baseline gap-2 text-2xl font-semibold tracking-tight text-balance break-words">
          <span className="min-w-0 break-words">{title}</span>
          {count !== undefined && <span className="text-base font-normal text-muted-foreground tabular-nums">{formatCount(count)}</span>}
        </h1>
        {badges !== undefined && <span className="flex flex-wrap items-center gap-1.5">{badges}</span>}
      </div>
      {lead !== undefined && <p className="max-w-prose text-sm text-pretty text-muted-foreground">{lead}</p>}
    </div>
  )
  // On a phone the page's own buttons get the full tap height, whatever pointer is reported.
  const tap = 'max-sm:[&_[data-slot=button]]:min-h-11 max-sm:[&_[data-slot=button]]:min-w-11'
  if (tools === undefined) {
    return (
      <header className="flex flex-wrap items-start justify-between gap-x-4 gap-y-3">
        {heading}
        {children !== undefined && <div className={cn('flex flex-wrap items-center gap-2', tap)}>{children}</div>}
      </header>
    )
  }
  return (
    <header className="grid grid-cols-[minmax(0,1fr)_auto] items-start gap-x-4 gap-y-3 @3xl:grid-cols-[minmax(0,1fr)_auto_auto]">
      {heading}
      {children !== undefined && (
        // Under the title on a phone, sharing the row evenly; beside the tools once there is room.
        <div className={cn('col-span-2 row-start-2 flex flex-wrap items-center gap-2 *:flex-1 @3xl:col-span-1 @3xl:col-start-2 @3xl:row-start-1 @3xl:*:flex-none', tap)}>
          {children}
        </div>
      )}
      <div className={cn('col-start-2 row-start-1 flex items-center gap-2 @3xl:col-start-3', tap)}>{tools}</div>
    </header>
  )
}

/** A part of a page: its heading as a question's heading reads, a count, its own controls, and one line on what it holds. */
export function SectionHeading({
  id,
  title,
  count,
  description,
  level = 'h2',
  children,
}: {
  id: string
  title: string
  count?: string
  description?: string
  level?: 'h2' | 'h3'
  children?: ReactNode
}) {
  const Heading = level
  return (
    <div className="flex flex-col gap-1">
      <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
        <Heading id={id} className="flex items-baseline gap-2 text-base font-semibold">
          {title}
          {count !== undefined && <span className="text-sm font-normal text-muted-foreground tabular-nums">{count}</span>}
        </Heading>
        {children !== undefined && <div className="flex flex-wrap items-center gap-2">{children}</div>}
      </div>
      {description !== undefined && <p className="max-w-prose text-sm text-muted-foreground">{description}</p>}
    </div>
  )
}

/** Read-only facts: a quiet label and its value per row, never styled as a field's label. */
export function Facts({ items, className }: { items: ReadonlyArray<{ label: string; value: ReactNode }>; className?: string }) {
  return (
    <dl className={cn('grid grid-cols-[minmax(0,auto)_minmax(0,1fr)] gap-x-4 gap-y-1.5 text-sm', className)}>
      {items.map((item) => (
        <div key={item.label} className="contents">
          <dt className="text-muted-foreground">{item.label}</dt>
          <dd className="min-w-0 break-words">{item.value}</dd>
        </div>
      ))}
    </dl>
  )
}

/** How long ago `at` was, in words ("5 min ago"), the full date on hover. */
export function Age({ at, className }: { at: string; className?: string }) {
  return (
    <time dateTime={at} title={formatFullDate(at)} className={cn('tabular-nums', className)}>
      {formatAge(at)}
    </time>
  )
}

/** A failed load: no mail server here, or the error with Retry. */
export function AdminLoadError({ error, fallback, onRetry }: { error: unknown; fallback: TranslationKey; onRetry: () => void }) {
  const t = useT()
  if (isNoServer(error)) {
    return (
      <Notice tone="neutral" className="max-w-2xl">
        {t('admin.noServer')}
      </Notice>
    )
  }
  return (
    <Notice
      tone={isMailServerDown(error) ? 'warning' : 'danger'}
      className="max-w-2xl"
      action={
        <Button type="button" variant="outline" size="sm" onClick={onRetry}>
          {t('admin.retry')}
        </Button>
      }
    >
      {adminErrorText(error, fallback)}
    </Notice>
  )
}

const NAME_WIDTHS = ['w-1/2', 'w-2/5', 'w-7/12']

/** Loading rows in the shape of a list. */
export function AdminListSkeleton({ rows = 3 }: { rows?: number }) {
  const t = useT()
  return (
    // The frame waits and fades in with its rows; a row is a name's line, as long as names run.
    <div className={`${FRAME} flex flex-col divide-y loading-in`} role="status">
      <span className="sr-only">{t('admin.loading')}</span>
      {Array.from({ length: rows }).map((_, i) => (
        <div key={i} className="flex h-10 items-center px-3">
          <Skeleton className={`h-3 max-w-80 ${NAME_WIDTHS[i % NAME_WIDTHS.length]}`} />
        </div>
      ))}
    </div>
  )
}

/** Where a list would be, when there is nothing in it: the list's frame with one quiet line, as an empty panel reads. */
export function EmptyLine({ children, action }: { children: ReactNode; action?: ReactNode }) {
  return (
    <div className={`${FRAME} flex flex-wrap items-center gap-x-3 gap-y-2 px-3 py-2.5 text-sm text-muted-foreground`}>
      <p className="min-w-0 flex-1">{children}</p>
      {action}
    </div>
  )
}

export { StatusBadge, type StatusTone } from '@eigenpost/ui/components/status-badge'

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

/** The one way something folds away on these pages: a quiet button with a turning chevron. */
export function Disclosure({
  label,
  defaultOpen = false,
  open,
  onOpenChange,
  heading = false,
  children,
}: {
  label: ReactNode
  defaultOpen?: boolean
  /** Opens a section of the page, so it reads as the page's other questions do: a heading with a chevron. */
  heading?: boolean
  /** Given, the page holds whether it's open. */
  open?: boolean
  onOpenChange?: (open: boolean) => void
  children: ReactNode
}) {
  return (
    <Collapsible defaultOpen={defaultOpen} open={open} onOpenChange={onOpenChange === undefined ? undefined : (next) => onOpenChange(next)}>
      <CollapsibleTrigger
        render={
          <Button
            type="button"
            variant="ghost"
            size="xs"
            className={cn(
              '-ms-2 [&[data-panel-open]>svg:first-child]:rotate-90 rtl:[&[data-panel-open]>svg:first-child]:-rotate-90',
              heading
                ? 'h-auto gap-1.5 px-2 py-1 text-base font-semibold hover:bg-transparent aria-expanded:bg-transparent dark:hover:bg-transparent'
                : 'text-muted-foreground hover:text-foreground',
            )}
          />
        }
      >
        <ChevronRightIcon className="transition-transform duration-(--motion-fast) ease-motion rtl:-scale-x-100" />
        {label}
      </CollapsibleTrigger>
      <CollapsibleContent className="pt-1.5">{children}</CollapsibleContent>
    </Collapsible>
  )
}

export function CopyButton({ text, label, className }: { text: string; label: string; className?: string }) {
  const copy = useCopyText()
  return (
    <Button type="button" variant="ghost" size="icon-sm" className={cn('shrink-0', className)} aria-label={label} onClick={() => void copy(text)}>
      <CopyIcon />
    </Button>
  )
}

/** A time as the message list writes it, the full date on hover. */
export function Time({ at, className }: { at: string; className?: string }) {
  return (
    <time dateTime={at} title={formatFullDate(at)} className={cn('tabular-nums', className)}>
      {formatMessageDate(at)}
    </time>
  )
}

/**
 * Asks before something that stops mail or can't be taken back by one click. The dialog stays while
 * the change is on its way and shows a refusal in place.
 */
export function ConfirmDialog({
  open,
  title,
  body,
  confirm,
  destructive = true,
  failed,
  onConfirm,
  onClose,
}: {
  open: boolean
  title: string
  body?: string
  confirm: string
  destructive?: boolean
  /** The line when the change fails without a reason of its own. */
  failed: TranslationKey
  onConfirm: () => Promise<void>
  onClose: () => void
}) {
  const t = useT()
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<string | null>(null)
  // The words stay while the dialog animates closed.
  const [kept, setKept] = useState({ title, body, confirm })
  if (open && (kept.title !== title || kept.body !== body || kept.confirm !== confirm)) {
    setKept({ title, body, confirm })
    setError(null)
  }

  async function handleConfirm() {
    setPending(true)
    setError(null)
    try {
      await onConfirm()
      onClose()
    } catch (err) {
      setError(adminErrorText(err, failed))
    } finally {
      setPending(false)
    }
  }

  return (
    <AlertDialog
      open={open}
      onOpenChange={(next) => {
        if (!next && !pending) onClose()
      }}
    >
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle className="break-words">{kept.title}</AlertDialogTitle>
        </AlertDialogHeader>
        {kept.body && <p className="text-sm text-muted-foreground">{kept.body}</p>}
        {error !== null && <Notice tone="danger">{error}</Notice>}
        <AlertDialogFooter>
          <AlertDialogCancel disabled={pending}>{t('common.cancel')}</AlertDialogCancel>
          <AlertDialogAction
            variant={destructive ? 'destructive' : 'default'}
            disabled={pending}
            focusableWhenDisabled
            onClick={() => void handleConfirm()}
          >
            {kept.confirm}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}

/**
 * Asks for the name to be typed before a delete or anything else hard to undo, so it never happens by
 * a slip. `expected` is compared without case.
 */
export function TypeToConfirmDialog({
  open,
  title,
  body,
  expected,
  typeLabel,
  confirm,
  failed,
  onConfirm,
  onClose,
}: {
  open: boolean
  title: string
  body?: string
  expected: string
  typeLabel: string
  confirm: string
  failed: TranslationKey
  /** Gets what was typed, for routes that want it sent back. */
  onConfirm: (typed: string) => Promise<void>
  onClose: () => void
}) {
  const t = useT()
  const id = useId()
  const [typed, setTyped] = useState('')
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [kept, setKept] = useState({ title, body, expected })
  if (open && kept.expected !== expected) {
    setKept({ title, body, expected })
    setTyped('')
    setError(null)
  }
  const matches = typed.trim().toLowerCase() === kept.expected.toLowerCase()

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!matches) return
    setPending(true)
    setError(null)
    try {
      await onConfirm(typed.trim())
      setTyped('')
      onClose()
    } catch (err) {
      setError(adminErrorText(err, failed))
    } finally {
      setPending(false)
    }
  }

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next && !pending) onClose()
      }}
    >
      <DialogContent>
        <DialogHeader>
          <DialogTitle className="pe-8 break-words leading-snug">{kept.title}</DialogTitle>
        </DialogHeader>
        {kept.body && <p className="text-sm text-muted-foreground">{kept.body}</p>}
        {error !== null && <Notice tone="danger">{error}</Notice>}
        <form id={`${id}-form`} className="flex flex-col gap-1.5" onSubmit={(event) => void handleSubmit(event)}>
          <Label htmlFor={`${id}-confirm`}>{typeLabel}</Label>
          <Input
            id={`${id}-confirm`}
            required
            autoFocus
            autoComplete="off"
            spellCheck={false}
            placeholder={kept.expected}
            value={typed}
            disabled={pending}
            onChange={(event) => setTyped(event.target.value)}
          />
        </form>
        <DialogFooter>
          <DialogClose render={<Button type="button" variant="outline" disabled={pending} />}>{t('common.cancel')}</DialogClose>
          <Button type="submit" form={`${id}-form`} variant="destructive" disabled={pending || !matches}>
            {confirm}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

/** A Cancel button for a dialog's footer. */
export function CancelButton({ disabled }: { disabled?: boolean }) {
  const t = useT()
  return <DialogClose render={<Button type="button" variant="outline" disabled={disabled} />}>{t('common.cancel')}</DialogClose>
}

export interface Choice {
  value: string
  label: string
}

/** A select whose list can be searched by typing, for lists that grow: mailboxes, domains. */
export function SearchableSelect({
  id,
  label,
  choices,
  value,
  onChange,
  disabled,
  placeholder,
  searchLabel,
  noMatch,
  errorId,
}: {
  id?: string
  /** Its name for a screen reader when no label element names it. */
  label?: string
  /** The id of the refusal shown under it, when there is one. */
  errorId?: string
  choices: readonly Choice[]
  value: string | null
  onChange: (value: string) => void
  disabled?: boolean
  placeholder?: string
  searchLabel: string
  noMatch: string
}) {
  const labelOf = (item: string) => choices.find((choice) => choice.value === item)?.label ?? item
  return (
    <Combobox
      items={choices.map((choice) => choice.value)}
      value={value}
      disabled={disabled}
      itemToStringLabel={labelOf}
      onValueChange={(next: string | null) => {
        if (next !== null) onChange(next)
      }}
    >
      <ComboboxPrimitive.Trigger
        id={id}
        aria-label={label === undefined ? undefined : `${label}, ${value === null ? (placeholder ?? '') : labelOf(value)}`}
        aria-describedby={errorId}
        aria-invalid={errorId !== undefined || undefined}
        render={
          <Button
            type="button"
            variant="outline"
            className="w-full min-w-0 justify-between px-2.5 font-normal data-popup-open:bg-muted dark:bg-input/30"
          />
        }
      >
        <span className={cn('min-w-0 truncate', value === null && 'text-muted-foreground')}>{value === null ? placeholder : labelOf(value)}</span>
        <ChevronsUpDownIcon data-icon="inline-end" className="text-muted-foreground" />
      </ComboboxPrimitive.Trigger>
      <ComboboxContent align="start">
        <ComboboxInput showTrigger={false} placeholder={searchLabel} aria-label={searchLabel} />
        <ComboboxEmpty>{noMatch}</ComboboxEmpty>
        <ComboboxList>
          {(item: string) => (
            <ComboboxItem key={item} value={item}>
              <span className="min-w-0 truncate">{labelOf(item)}</span>
            </ComboboxItem>
          )}
        </ComboboxList>
      </ComboboxContent>
    </Combobox>
  )
}
