/**
 * The brand's fields, as the Brand page shows them: its files as tiles that show what is stored, what will
 * be saved and what shows instead when there is none; colours as a swatch and their hex value; folded parts
 * of the page; and the preview's drawings.
 */
import { useEffect, useRef, useState, type ClipboardEvent, type DragEvent, type ReactNode } from 'react'
import { ChevronRightIcon, UploadIcon, XIcon } from 'lucide-react'
import { Button } from '@eigenpost/ui/components/button'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@eigenpost/ui/components/collapsible'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { StatusBadge } from '@eigenpost/ui/components/status-badge'
import { cn } from '@eigenpost/ui/lib/utils'
import { useT } from '@/i18n'
import { ACCEPT, LOGO_MAX_WIDTH, NO_CHOICE, fileProblem, fileRule, imageSize, useFileUrl, type BrandFileKind, type FileChoice } from '@/brand-files'
import { DEFAULT_SURFACES, HEX, paletteFor, textOn, type BrandMode, type Palette } from '@/brand-colors'

/** An image's kind and size, read from a picked file or fetched from where it is stored. */
interface Facts {
  type: 'SVG' | 'PNG' | null
  width: number
  height: number
}

function useFacts(url: string | null, file: File | null): Facts | null {
  const [facts, setFacts] = useState<{ url: string; facts: Facts | null } | null>(null)
  useEffect(() => {
    if (url === null) return
    let cancelled = false
    void (async () => {
      let type: Facts['type'] = null
      const mime = file?.type ?? (await fetch(url, { method: 'HEAD' }).then((response) => response.headers.get('content-type'), () => null))
      if (mime?.startsWith('image/svg')) type = 'SVG'
      else if (mime?.startsWith('image/png')) type = 'PNG'
      const size = await imageSize(url)
      if (!cancelled) setFacts({ url, facts: size === null ? null : { type, ...size } })
    })()
    return () => {
      cancelled = true
    }
  }, [url, file])
  return url !== null && facts?.url === url ? facts.facts : null
}

/** How a tile draws its image: a full logo at its height in the real box, a mark at 1× and 2×, an icon. */
type Drawing = { kind: 'logo'; height: number } | { kind: 'mark' } | { kind: 'icon' } | { kind: 'favicon' }

function Thumb({ url, drawing, plate }: { url: string; drawing: Drawing; plate: string | null }) {
  const onPlate = (child: ReactNode, compact: boolean) =>
    plate === null ? (
      child
    ) : (
      <span className={cn('flex min-w-0 shrink-0 rounded-lg', compact ? 'p-1' : 'px-2 py-1.5')} style={{ background: plate }}>
        {child}
      </span>
    )
  if (drawing.kind === 'logo') {
    return onPlate(
      <span className="flex items-center overflow-hidden" style={{ maxWidth: LOGO_MAX_WIDTH, height: drawing.height }}>
        <img src={url} alt="" className="h-full w-auto max-w-none object-contain object-left" />
      </span>,
      false,
    )
  }
  if (drawing.kind === 'mark') {
    return (
      <span className="flex items-end gap-3">
        {onPlate(<img src={url} alt="" className="size-6 object-contain" />, true)}
        {onPlate(<img src={url} alt="" className="size-12 object-contain" />, true)}
      </span>
    )
  }
  if (drawing.kind === 'icon') return <img src={url} alt="" className="size-12 rounded-xl object-contain" />
  return (
    <span className="flex items-end gap-3">
      <img src={url} alt="" className="size-4 object-contain" />
      <img src={url} alt="" className="size-8 object-contain" />
    </span>
  )
}

/**
 * One file of the brand as a tile: what is stored on that mode's page colour with its kind and size,
 * Replace and Remove; a picked file marked New with Undo; a removed one greyed with Undo and what shows
 * instead; and, with none, a drop zone showing what shows instead. A file can also be dropped on it or
 * pasted while it has the focus.
 */
export function FileTile({
  id,
  kind,
  caption,
  captionHidden = false,
  ruleShown = false,
  fileName,
  storedUrl,
  choice,
  page,
  plate = null,
  logoHeight = 32,
  fallback,
  notes = [],
  error,
  onChoice,
  onPicked,
}: {
  id: string
  kind: BrandFileKind
  /** The tile's visible caption: "Light", "Home screen". */
  caption: string
  /** Alone in its row, the row's title says it: the caption is read but not shown. */
  captionHidden?: boolean
  /** Shows its own rule under it, for a row whose tiles take different files. */
  ruleShown?: boolean
  /** The file's full name for the buttons' names: "dark logo". */
  fileName: string
  storedUrl: string | null
  choice: FileChoice
  /** That mode's page colour, which the image is drawn on. */
  page: string
  /** The plate behind it in that mode, for logos and marks. */
  plate?: string | null
  logoHeight?: number
  /** What shows instead while there is none: its image, if any, and in words. */
  fallback: { url: string | null; label: string }
  /** Quiet notes about the file shown, such as "Not square". */
  notes?: string[]
  /** The server's refusal of this file. */
  error: string | null
  onChoice: (choice: FileChoice) => void
  /** A file was taken, for the preview to show it. */
  onPicked?: () => void
}) {
  const t = useT()
  const input = useRef<HTMLInputElement>(null)
  const pickedUrl = useFileUrl(choice.file)
  const [over, setOver] = useState(false)
  const removed = choice.remove && choice.file === null && storedUrl !== null
  const shownUrl = pickedUrl ?? (choice.remove ? null : storedUrl)
  const facts = useFacts(shownUrl ?? (removed ? storedUrl : null), choice.file)
  const drawing: Drawing = kind === 'logo' ? { kind, height: logoHeight } : { kind }
  const problem = choice.error ?? error
  const errorId = `${id}-error`
  const ruleId = `${id}-rule`

  async function take(file: File | undefined) {
    if (file === undefined) return
    const refusal = await fileProblem(kind, file, t)
    if (input.current !== null) input.current.value = ''
    if (refusal !== null) {
      onChoice({ ...choice, error: refusal })
      return
    }
    onChoice({ file, remove: false, error: null })
    onPicked?.()
  }

  function onDrop(event: DragEvent) {
    event.preventDefault()
    setOver(false)
    void take(event.dataTransfer.files[0])
  }

  function onPaste(event: ClipboardEvent) {
    const file = event.clipboardData.files[0]
    if (file === undefined) return
    event.preventDefault()
    void take(file)
  }

  const choose = () => input.current?.click()
  const undo = () => onChoice(NO_CHOICE)
  const meta = facts === null ? null : [facts.type, facts.width > 0 ? `${facts.width}×${facts.height}` : null].filter(Boolean).join(' · ')

  return (
    <div
      role="group"
      aria-labelledby={`${id}-caption`}
      aria-describedby={problem !== null ? errorId : ruleId}
      className="flex min-w-0 flex-col gap-2"
      onPaste={onPaste}
      onDragOver={(event) => {
        event.preventDefault()
        setOver(true)
      }}
      onDragLeave={() => setOver(false)}
      onDrop={onDrop}
    >
      <span id={`${id}-caption`} className={captionHidden ? 'sr-only' : 'text-xs font-medium text-muted-foreground'}>
        {caption}
      </span>
      <input ref={input} type="file" tabIndex={-1} aria-hidden="true" accept={ACCEPT[kind]} className="sr-only" onChange={(event) => void take(event.target.files?.[0])} />
      {shownUrl === null && !removed ? (
        // Empty: the whole tile chooses a file, and shows what shows instead.
        <button
          id={`${id}-choose`}
          type="button"
          aria-label={t('admin.brand.chooseFile', { file: fileName })}
          aria-describedby={problem !== null ? errorId : ruleId}
          onClick={choose}
          className={cn(
            'group flex min-h-24 flex-col items-start justify-between gap-3 rounded-lg border border-dashed border-muted-foreground/40 p-3 text-start outline-none transition-colors hover:border-muted-foreground/70 focus-visible:ring-2 focus-visible:ring-ring',
            over && 'border-ring bg-muted/40',
            problem !== null && 'border-destructive',
          )}
        >
          <span className="flex min-h-12 items-center opacity-45">{fallback.url !== null ? <Thumb url={fallback.url} drawing={drawing} plate={plate} /> : null}</span>
          <span className="flex w-full flex-wrap items-center justify-between gap-2 text-xs">
            <span className="text-muted-foreground">{t('admin.brand.shows', { what: fallback.label })}</span>
            <span className="inline-flex items-center gap-1 font-medium">
              <UploadIcon aria-hidden="true" className="size-3.5" />
              {t('admin.brand.choose')}
            </span>
          </span>
        </button>
      ) : (
        <div className={cn('flex flex-col overflow-hidden rounded-lg border', over && 'ring-2 ring-ring', problem !== null && 'border-destructive')}>
          <div className={cn('flex min-h-20 items-center px-3 py-3 transition-opacity', removed && 'opacity-35 grayscale')} style={{ background: page }}>
            <Thumb url={(removed ? storedUrl : shownUrl) ?? ''} drawing={drawing} plate={plate} />
          </div>
          <div className="flex flex-wrap items-center gap-x-2 gap-y-1 border-t bg-card px-3 py-2 text-xs">
            {choice.file !== null && <StatusBadge tone="neutral">{t('admin.brand.new')}</StatusBadge>}
            {removed && <StatusBadge tone="warning">{t('admin.brand.removed')}</StatusBadge>}
            <span className="min-w-0 flex-1 truncate text-muted-foreground" dir="ltr">
              {removed ? t('admin.brand.shows', { what: fallback.label }) : (choice.file?.name ?? meta ?? '')}
            </span>
            <span className="ms-auto flex shrink-0 items-center gap-1">
              {choice.file !== null || removed ? (
                <Button type="button" variant="ghost" size="xs" aria-label={t('admin.brand.undoFile', { file: fileName })} onClick={undo}>
                  {t('admin.brand.undo')}
                </Button>
              ) : (
                <>
                  <Button id={`${id}-choose`} type="button" variant="outline" size="xs" aria-label={t('admin.brand.replaceFile', { file: fileName })} onClick={choose}>
                    {t('admin.brand.replace')}
                  </Button>
                  <Button type="button" variant="ghost" size="xs" aria-label={t('admin.brand.removeFile', { file: fileName })} onClick={() => onChoice({ file: null, remove: true, error: null })}>
                    {t('admin.brand.remove')}
                  </Button>
                </>
              )}
            </span>
          </div>
        </div>
      )}
      {!removed && notes.length > 0 && <p className="text-xs text-muted-foreground">{notes.join(' · ')}</p>}
      {problem !== null && (
        <p id={errorId} role="alert" className="text-xs text-destructive">
          {problem}
        </p>
      )}
      <span id={ruleId} className={ruleShown ? 'text-xs text-muted-foreground' : 'sr-only'}>
        {fileRule(kind, t)}
      </span>
    </div>
  )
}

/** A row of tiles under its name, the rule for its files under them, side by side from a narrow width up. */
export function FileRow({ id, title, rule, children }: { id: string; title: string; rule?: string; children: ReactNode }) {
  return (
    <div role="group" aria-labelledby={`${id}-title`} className="flex flex-col gap-2">
      <h3 id={`${id}-title`} className="text-sm font-medium">
        {title}
      </h3>
      <div className="grid gap-3 @md:grid-cols-2">{children}</div>
      {rule !== undefined && <p className="text-xs text-muted-foreground">{rule}</p>}
    </div>
  )
}

/**
 * One colour: a swatch, its hex value, and a small × to unset it once set. Unset, the swatch shows the
 * colour that applies instead with a dashed edge, and the hex field names it as its placeholder (or a
 * word, such as "Same as light"). The swatch opens the system picker for a pointer; the keyboard types
 * the hex, so the swatch takes no tab stop.
 */
export function ColourField({
  id,
  label,
  labelHidden = false,
  pickerLabel,
  resetLabel,
  value,
  fallback,
  placeholder,
  error,
  note,
  onChange,
}: {
  id: string
  label: string
  /** The label is for screen readers only, where a column heading says it. */
  labelHidden?: boolean
  /** The swatch's name: "Pick Page colour, dark". */
  pickerLabel: string
  /** The ×'s name: "Reset Page colour". */
  resetLabel: string
  value: string
  /** The colour that applies while unset. */
  fallback: string
  /** The hex field's placeholder; the fallback's hex when not given. */
  placeholder?: string
  error?: string | null
  /** A short word beside the field, such as "Too faint"; not a refusal. */
  note?: string | null
  onChange: (value: string) => void
}) {
  const typed = value.trim()
  const valid = HEX.test(typed)
  const empty = typed === ''
  const errorId = `${id}-error`
  const noteId = `${id}-note`
  const describedBy = [error ? errorId : null, note ? noteId : null].filter((item) => item !== null).join(' ') || undefined
  return (
    <div className="flex min-w-0 flex-col gap-1.5">
      <Label htmlFor={id} className={cn(labelHidden && 'sr-only')}>
        {label}
      </Label>
      <div className="flex items-center gap-2">
        <span className="relative flex shrink-0">
          <input
            type="color"
            tabIndex={-1}
            aria-label={pickerLabel}
            value={valid ? typed.toLowerCase() : fallback}
            onChange={(event) => onChange(event.target.value)}
            className="peer absolute inset-0 size-full cursor-pointer opacity-0"
          />
          <span
            aria-hidden="true"
            className={cn('size-8 rounded-lg border-2 pointer-coarse:size-11', empty || !valid ? 'border-dashed border-muted-foreground' : 'border-input')}
            style={{ background: valid ? typed : fallback }}
          />
        </span>
        <div className="relative min-w-0 flex-1">
          <Input
            id={id}
            autoComplete="off"
            spellCheck={false}
            dir="ltr"
            placeholder={placeholder ?? fallback}
            className={cn('font-mono placeholder:font-sans placeholder:italic', !empty && 'pe-8')}
            value={value}
            aria-invalid={Boolean(error) || (!empty && !valid) || undefined}
            aria-describedby={describedBy}
            onChange={(event) => onChange(event.target.value)}
          />
          {!empty && (
            <Button
              type="button"
              variant="ghost"
              size="icon-xs"
              aria-label={resetLabel}
              className="absolute end-1 top-1/2 -translate-y-1/2 text-muted-foreground hover:text-foreground"
              onClick={() => onChange('')}
            >
              <XIcon />
            </Button>
          )}
        </div>
        {note && (
          <span id={noteId} className="shrink-0 text-sm text-destructive">
            {note}
          </span>
        )}
      </div>
      {error && (
        <p id={errorId} role="alert" className="text-sm text-destructive">
          {error}
        </p>
      )}
    </div>
  )
}

/** A part of the page: its title, and its fields under it. */
export function BrandCard({ id, title, children }: { id: string; title: string; children: ReactNode }) {
  return (
    <section aria-labelledby={`${id}-title`} className="flex flex-col gap-4">
      <h2 id={`${id}-title`} className="text-base font-semibold">
        {title}
      </h2>
      <div className="flex flex-col gap-6">{children}</div>
    </section>
  )
}

/** A section's less used settings, folded under a small toggle that counts what in them is set. */
export function MoreOptions({ id, open, onOpenChange, count, children }: { id: string; open: boolean; onOpenChange: (open: boolean) => void; count: number; children: ReactNode }) {
  const t = useT()
  return (
    <Collapsible open={open} onOpenChange={onOpenChange} className="border-t pt-3">
      <CollapsibleTrigger
        aria-controls={`${id}-panel`}
        className="-ms-1 inline-flex min-h-8 items-center gap-1.5 rounded-md px-1 text-sm text-muted-foreground outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring pointer-coarse:min-h-11 [&[data-panel-open]>svg]:rotate-90 rtl:[&[data-panel-open]>svg]:-rotate-90"
      >
        <ChevronRightIcon aria-hidden="true" className="size-4 shrink-0 transition-transform duration-(--motion-fast) ease-motion rtl:-scale-x-100" />
        {t('admin.brands.moreOptions')}
        {count > 0 && <StatusBadge tone="neutral">{t('admin.brand.setCount', { count })}</StatusBadge>}
      </CollapsibleTrigger>
      <CollapsibleContent id={`${id}-panel`}>
        <div className="flex flex-col gap-6 pt-4">{children}</div>
      </CollapsibleContent>
    </Collapsible>
  )
}

/** A part folded to its title until opened; the title is the one button that opens it. */
export function FoldCard({
  id,
  title,
  open,
  onOpenChange,
  children,
}: {
  id: string
  title: string
  open: boolean
  onOpenChange: (open: boolean) => void
  children: ReactNode
}) {
  return (
    <section aria-labelledby={`${id}-title`}>
      <Collapsible open={open} onOpenChange={onOpenChange}>
        <h2 id={`${id}-title`} className="text-base font-semibold">
          <CollapsibleTrigger
            aria-controls={`${id}-panel`}
            className="-ms-1 inline-flex min-h-8 items-center gap-1 rounded-md px-1 text-start outline-none focus-visible:ring-2 focus-visible:ring-ring pointer-coarse:min-h-11 [&[data-panel-open]>svg]:rotate-90 rtl:[&[data-panel-open]>svg]:-rotate-90"
          >
            <ChevronRightIcon aria-hidden="true" className="size-4 shrink-0 transition-transform duration-(--motion-fast) ease-motion rtl:-scale-x-100" />
            {title}
          </CollapsibleTrigger>
        </h2>
        <CollapsibleContent id={`${id}-panel`}>
          <div className="flex flex-col gap-5 pt-4">{children}</div>
        </CollapsibleContent>
      </Collapsible>
    </section>
  )
}

/** The pages the preview draws. */
export type PreviewPage = 'webmail' | 'signIn' | 'tab'

/** The logo or mark on its plate when the brand sets one, as the apps draw it: rounded-lg, a little room around it. */
function OnPlate({ colour, compact = false, children }: { colour: string | null; compact?: boolean; children: ReactNode }) {
  if (colour === null) return children
  return (
    <span className={cn('flex min-w-0 shrink-0 rounded-lg', compact ? 'p-0.5' : 'px-2 py-1.5')} style={{ background: colour }}>
      {children}
    </span>
  )
}

/**
 * One page of the brand in one mode, in miniature: the webmail (a browser tab with its icon, the sidebar
 * open or collapsed with the mark and, open, the name; an accent button), the sign-in page (the full logo
 * above a card with its fields and the accent button), or the browser's tab strip with the tab icon at a
 * size that can be judged. A drawing only: what it shows in words is said beside it.
 */
export function ModePreview({
  page,
  mode,
  collapsed,
  name,
  logoUrl,
  markUrl,
  tabIconUrl,
  logoHeight,
  logoBackground,
  radius,
  accent,
  surfaces,
}: {
  page: PreviewPage
  mode: BrandMode
  /** The webmail's sidebar collapsed. */
  collapsed: boolean
  name: string
  logoUrl: string | null
  /** The sidebar's mark, its fallbacks already worked out; null draws the name's letter. */
  markUrl: string | null
  tabIconUrl: string
  logoHeight: number
  /** The plate behind the logo and mark in this mode; `null` for none. */
  logoBackground: string | null
  /** The brand's radius, a CSS length. */
  radius: string
  /** The accent this mode uses, when it reads there; `null` for the default. */
  accent: string | null
  surfaces: Partial<Palette>
}) {
  const t = useT()
  const palette = paletteFor(mode, surfaces)
  const primary = accent ?? palette.highlight
  const letter = (
    <span className="flex size-5 shrink-0 items-center justify-center rounded text-[0.625rem] font-semibold" style={{ background: primary, color: textOn(primary) }}>
      {name.charAt(0).toUpperCase()}
    </span>
  )
  const frame = 'overflow-hidden rounded-lg border text-[0.6875rem]'

  if (page === 'tab') {
    // The browser's own colours, not the brand's: the icon has to show on them.
    const chrome = DEFAULT_SURFACES[mode]
    return (
      <div aria-hidden="true" inert className={cn(frame, 'text-sm')} style={{ background: chrome.background, color: chrome.foreground, borderColor: chrome.border }}>
        <div className="flex items-end gap-1 px-2 pt-2" style={{ background: chrome.muted }}>
          <span className="flex min-w-0 max-w-56 flex-1 items-center gap-2 rounded-t-lg px-3 py-2" style={{ background: chrome.background }}>
            <img src={tabIconUrl} alt="" className="size-5 shrink-0 object-contain" />
            <span className="truncate">{name}</span>
            <XIcon className="ms-auto size-3.5 shrink-0" style={{ color: chrome.mutedForeground }} />
          </span>
          <span className="flex w-16 shrink-0 items-center gap-2 px-3 py-2">
            <span className="size-4 shrink-0 rounded-sm" style={{ background: chrome.border }} />
            <span className="h-2 flex-1 rounded" style={{ background: chrome.border }} />
          </span>
        </div>
        <div className="px-2 py-2">
          <span className="block h-6 rounded-full" style={{ background: chrome.muted }} />
        </div>
      </div>
    )
  }

  if (page === 'signIn') {
    return (
      <div aria-hidden="true" inert className={cn(frame, 'flex flex-col items-center gap-3 px-3 py-5')} style={{ background: palette.background, color: palette.foreground, borderColor: palette.border }}>
        <div className="flex max-w-full justify-center">
          {logoUrl !== null ? (
            <OnPlate colour={logoBackground}>
              <span className="flex items-center overflow-hidden" style={{ maxWidth: LOGO_MAX_WIDTH, height: logoHeight }}>
                <img src={logoUrl} alt="" className="h-full w-auto max-w-none object-contain" />
              </span>
            </OnPlate>
          ) : (
            <span className="flex min-w-0 items-center gap-1.5">
              {letter}
              <span className="truncate font-semibold">{name}</span>
            </span>
          )}
        </div>
        <div className="flex w-full max-w-60 flex-col gap-2.5 border p-3" style={{ background: palette.card, borderColor: palette.border, borderRadius: `calc(${radius} * 1.4)` }}>
          <span className="text-xs font-medium">{t('auth.actions.signIn')}</span>
          {[t('auth.fields.email'), t('auth.fields.password')].map((label) => (
            <span key={label} className="flex flex-col gap-1">
              <span>{label}</span>
              <span className="h-6 border" style={{ borderColor: palette.input, borderRadius: radius }} />
            </span>
          ))}
          <span className="mt-1 flex h-6 items-center justify-center font-medium" style={{ background: primary, color: textOn(primary), borderRadius: radius }}>
            {t('auth.actions.signIn')}
          </span>
        </div>
      </div>
    )
  }

  const mark =
    markUrl !== null ? (
      <OnPlate colour={logoBackground} compact>
        <img src={markUrl} alt="" className="size-5 shrink-0 object-contain" />
      </OnPlate>
    ) : (
      letter
    )
  return (
    <div aria-hidden="true" inert className={frame} style={{ background: palette.background, color: palette.foreground, borderColor: palette.border }}>
      <div className="flex items-center gap-1.5 px-2 py-1.5" style={{ background: palette.muted }}>
        <span className="flex min-w-0 max-w-40 items-center gap-1.5 rounded-t-md px-2 py-1" style={{ background: palette.background }}>
          <img src={tabIconUrl} alt="" className="size-3.5 shrink-0 object-contain" />
          <span className="truncate">{name}</span>
        </span>
      </div>
      <div className="flex min-h-44">
        <div
          className={cn('flex shrink-0 flex-col gap-2 border-e p-2', collapsed ? 'w-10 items-center' : 'w-36')}
          style={{ background: palette.sidebar, color: palette.sidebarForeground, borderColor: palette.border }}
        >
          <div className="flex min-h-6 min-w-0 items-center gap-1.5">
            {mark}
            {!collapsed && <span className="truncate font-semibold">{name}</span>}
          </div>
          <span className={cn('h-5 rounded', collapsed ? 'w-5' : 'w-full')} style={{ background: primary }} />
          {[0.75, 0.66].map((width) => (
            <span key={width} className={cn('h-2 rounded', collapsed && 'w-4')} style={{ background: palette.border, width: collapsed ? undefined : `${width * 100}%` }} />
          ))}
        </div>
        <div className="flex min-w-0 flex-1 flex-col">
          <div className="flex items-center gap-2 border-b px-2 py-1.5" style={{ borderColor: palette.border }}>
            <span className="h-2 flex-1 rounded" style={{ background: palette.muted }} />
          </div>
          <div className="flex flex-1 flex-col gap-1.5 p-2">
            {/* The open message, tinted in the highlight as the webmail marks the selection. */}
            <div
              className="flex flex-col gap-1 rounded-md border p-2"
              style={{ background: `color-mix(in srgb, ${palette.highlight} 14%, ${palette.card})`, borderColor: `color-mix(in srgb, ${palette.highlight} 40%, ${palette.border})` }}
            >
              <span className="h-2 w-1/2 rounded" style={{ background: palette.foreground }} />
              <span className="h-2 w-3/4 rounded" style={{ background: palette.mutedForeground }} />
            </div>
          </div>
        </div>
      </div>
    </div>
  )
}
