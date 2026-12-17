/**
 * The admin app's Brands pages. Brands lists the named designs, each with its mark and how many web
 * addresses, mail domains and people it applies to. A brand opens on its own page (`/brands/:id`,
 * `/brands/new` for a new one, every part on one page), in its own sidebar: Overview (its name), Logo and
 * icons, Colours, Emails, Used by and Language, a live preview beside each. The pages are one form: one
 * Save keeps all of it. Making a brand apply to something takes it from any other.
 */
import { useCallback, useId, useState, type FormEvent, type ReactNode } from 'react'
import { Link, Navigate, useLocation, useNavigate, useParams } from 'react-router'
import { AtSignIcon, GlobeIcon, MonitorIcon, PlusIcon } from 'lucide-react'
import { ApiError, createBrand, deleteBrand, getSettings, listBrands, listUsers, setBrandAssignments, updateBrand } from '@eigenpost/api'
import type { AdminBrand, AdminBrandAssignments, AdminBrandFields, AdminBrandFiles, BrandSurfaces } from '@eigenpost/api/types'
import { Button } from '@eigenpost/ui/components/button'
import { Spinner } from '@eigenpost/ui/components/spinner'
import { Card, CardContent } from '@eigenpost/ui/components/card'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { DropdownMenuItem, DropdownMenuSeparator } from '@eigenpost/ui/components/dropdown-menu'
import { Notice } from '@eigenpost/ui/components/notice'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@eigenpost/ui/components/select'
import { UnavailableIf } from '@eigenpost/ui/components/unavailable'
import { useNotify } from '@eigenpost/ui/lib/notify'
import { cn } from '@eigenpost/ui/lib/utils'
import { BrandMail } from '@/sections/brand-mail'
import { BrandCard, ColourField, FileRow, FileTile, FoldCard, ModePreview, MoreOptions, type PreviewPage } from '@/brand-fields'
import { LOGO_MAX_WIDTH, NO_CHOICE, useFileUrl, useShownSize, type BrandFileKind, type FileChoice } from '@/brand-files'
import { DEFAULT_RADIUS, DEFAULT_SURFACES, HEX, MIN_TEXT_CONTRAST, accentReads, contrast, lookColours, lookOf, paletteFor, readableShade, textOn, type BackgroundLook, type BrandMode, type SurfaceKey } from '@/brand-colors'
import { useLeaveGuard } from '@/use-leave-guard'
import { AdminListSkeleton, AdminLoadError, ConfirmDialog, EmptyLine, Facts, Page, PageHeader, Segmented, TypeToConfirmDialog } from '@/sections/admin-shared'
import { DataCell, DataRow, DataTable, RowMenu } from '@/data-table'
import { PickList } from '@/sections/access-rows'
import { SaveBar } from '@/sections/settings-card'
import { isHostName } from '@/patterns'
import { adminErrorText, useAdminLoad } from '@/use-admin'
import { useDomains } from '@/domains-state'
import { useAppInfo } from '@/app-info-state'
import { hostOf } from '@/admin-host-rules'
import { useOfflineReason } from '@/offline'
import { useTrailName } from '@/trail'
import { BRAND_PAGES, brandPath, pageOf, type BrandPage } from '@/brand-pages'
import { languages, useT, type Translate, type TranslationKey } from '@/i18n'

const COLUMNS = '@3xl:grid-cols-[minmax(0,1.2fr)_minmax(0,2fr)]'

export function BrandsSection() {
  const t = useT()
  const { data, error, reload } = useAdminLoad(listBrands)
  const offlineReason = useOfflineReason()

  return (
    <Page width="wide">
      <PageHeader title={t('admin.section.brands')} lead={t('admin.brands.lead')} count={data?.length}>
        <UnavailableIf reason={offlineReason}>
          <Button render={<Link to="/brands/new" />} nativeButton={false}>
            <PlusIcon data-icon="inline-start" />
            {t('admin.brands.new')}
          </Button>
        </UnavailableIf>
      </PageHeader>

      {error !== null && <AdminLoadError error={error} fallback="admin.brand.loadFailed" onRetry={reload} />}
      {data === null && error === null && <AdminListSkeleton rows={3} />}
      {data !== null && data.length === 0 && <EmptyLine>{t('admin.brands.none')}</EmptyLine>}
      {data !== null && data.length > 0 && (
        <DataTable label={t('admin.section.brands')} columns={COLUMNS} heads={[t('admin.brand.name'), t('admin.brands.appliesTo')]}>
          {data.map((brand) => (
            <DataRow key={brand.id} columns={COLUMNS}>
              <DataCell kind="main">
                <Link
                  to={brandPath(brand.id)}
                  className="inline-flex min-h-6 max-w-full items-center gap-2.5 rounded-sm font-medium break-all underline-offset-4 outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring pointer-coarse:min-h-11"
                >
                  <BrandThumb brand={brand} />
                  {brand.name}
                </Link>
              </DataCell>
              <DataCell label={t('admin.brands.appliesTo')}>
                <AppliesTo brand={brand} />
              </DataCell>
            </DataRow>
          ))}
        </DataTable>
      )}
    </Page>
  )
}

/** A brand's mark in the list: its icon, else its mark, else its logo, else its first letter on its accent. */
function BrandThumb({ brand }: { brand: AdminBrand }) {
  const src = brand.iconUrl ?? brand.markUrl ?? brand.logoUrl
  if (src !== null) {
    return (
      <span aria-hidden="true" className="flex h-7 w-12 shrink-0 items-center justify-center overflow-hidden rounded-md border bg-background p-0.5">
        <img src={src} alt="" className="max-h-full max-w-full object-contain" />
      </span>
    )
  }
  const accent = brand.accent !== null && HEX.test(brand.accent) ? brand.accent : null
  return (
    <span
      aria-hidden="true"
      className={cn('flex h-7 w-12 shrink-0 items-center justify-center rounded-md border text-xs font-semibold', accent === null && 'bg-muted text-muted-foreground')}
      style={accent === null ? undefined : { background: accent, color: textOn(accent) }}
    >
      {brand.name.charAt(0).toUpperCase()}
    </span>
  )
}

/** What a brand applies to, by kind: "2 addresses · 1 domain · 3 people". */
function AppliesTo({ brand }: { brand: AdminBrand }) {
  const t = useT()
  const parts: string[] = []
  if (brand.hosts.length > 0) parts.push(t('admin.brands.addressCount', { count: brand.hosts.length }))
  if (brand.domains.length > 0) parts.push(t('admin.brands.domainCount', { count: brand.domains.length }))
  if (brand.users.length > 0) parts.push(t('admin.brands.people', { count: brand.users.length }))
  if (parts.length === 0) return <span className="text-muted-foreground">{t('admin.brands.givenToNone')}</span>
  const all = [...brand.hosts, ...brand.domains, ...brand.users].join(', ')
  return (
    <span className="block truncate" title={all}>
      {parts.join(' · ')}
    </span>
  )
}

/** One brand's page, a new brand's, or a copy of one (`/brands/new` with the brand to copy in its state). */
export function BrandEditor() {
  const t = useT()
  const { id = '', page: asked = '' } = useParams()
  const location = useLocation()
  const page = BRAND_PAGES.find((item) => item === asked)
  const isNew = id === 'new'
  const copyOf = isNew ? copyOfState(location.state) : null
  const { data, error, reload } = useAdminLoad(listBrands)
  const brand = isNew ? null : (data?.find((item) => item.id === id) ?? null)
  const copy = copyOf === null ? null : (data?.find((item) => item.id === copyOf) ?? null)
  const waiting = (!isNew || copyOf !== null) && data === null
  useTrailName(brand?.name ?? null)

  return (
    <Page width="wide">
      {error !== null && <AdminLoadError error={error} fallback="admin.brand.loadFailed" onRetry={reload} />}
      {waiting && error === null && <AdminListSkeleton rows={3} />}
      {!isNew && data !== null && brand === null && (
        <EmptyLine>
          {t('admin.brands.unknown')}{' '}
          <Link to="/brands" className="underline underline-offset-4">
            {t('admin.section.brands')}
          </Link>
        </EmptyLine>
      )}
      {page === undefined && <Navigate to={brandPath(id)} replace />}
      {isNew && !waiting && <BrandForm key={`new-${copy?.id ?? ''}`} brand={null} copy={copy} brands={data ?? []} page={null} onSaved={reload} />}
      {brand !== null && page !== undefined && (
        // Kept across the brand's pages, so what is typed on one is still there on another and one Save keeps all of it.
        <BrandForm key={`${brand.id}-${JSON.stringify(brand)}`} brand={brand} copy={null} brands={data ?? []} page={page} onSaved={reload} />
      )}
    </Page>
  )
}

function copyOfState(state: unknown): string | null {
  if (typeof state !== 'object' || state === null || !('copyOf' in state)) return null
  return typeof state.copyOf === 'string' ? state.copyOf : null
}

/** The colours in the order the page lists them, with their plain names. */
const COLOURS: ReadonlyArray<{ key: SurfaceKey; label: TranslationKey }> = [
  { key: 'background', label: 'admin.brand.colour.background' },
  { key: 'card', label: 'admin.brand.colour.card' },
  { key: 'sidebar', label: 'admin.brand.colour.sidebar' },
  { key: 'border', label: 'admin.brand.colour.border' },
  { key: 'foreground', label: 'admin.brand.colour.foreground' },
  { key: 'mutedForeground', label: 'admin.brand.colour.mutedForeground' },
  { key: 'muted', label: 'admin.brand.colour.muted' },
  { key: 'highlight', label: 'admin.brand.colour.highlight' },
  { key: 'sidebarForeground', label: 'admin.brand.colour.sidebarForeground' },
  { key: 'input', label: 'admin.brand.colour.input' },
]

const LOGO_HEIGHT = { min: 16, max: 64, stored: 24 }

/** A new brand's logo height: taller than the server's default, which is small for a wordmark. */
const NEW_LOGO_HEIGHT = 32

/** The Language choice for none: visitors keep their own choice. */
const NO_LANGUAGE = 'none'

/** A mode's colours as typed, every key there ('' for the default). */
type Typed = Record<SurfaceKey, string>

function typedFrom(surfaces: BrandSurfaces | null | undefined): Typed {
  const typed = {} as Typed
  for (const { key } of COLOURS) typed[key] = surfaces?.[key] ?? ''
  return typed
}

const NO_COLOURS = typedFrom(null)

/** Exactly what the server takes: each set colour, lower-cased; the unset ones left out. */
function surfacesFrom(typed: Typed, logoBackground = ''): BrandSurfaces {
  const surfaces: BrandSurfaces = {}
  for (const { key } of COLOURS) {
    const value = typed[key].trim()
    if (value !== '') surfaces[key] = value.toLowerCase()
  }
  if (logoBackground.trim() !== '') surfaces.logoBackground = logoBackground.trim().toLowerCase()
  return surfaces
}

/** A logo background as the preview draws it: the colour when it is one, else no plate. */
function plateColour(value: string): string | null {
  const typed = value.trim()
  return HEX.test(typed) ? typed.toLowerCase() : null
}

/** The dark accent worked out from the accent: the nearest readable shade when the accent is too faint on the dark page, else none. */
function derivedDarkAccent(accent: string, surfaces: BrandSurfaces | null | undefined): string | null {
  const value = accent.trim()
  if (!HEX.test(value)) return null
  const page = paletteFor('dark', surfaces ?? {}).background
  return accentReads(value, page) === false ? readableShade(value, page) : null
}

/** How many of a mode's colours are set. */
const setCount = (typed: Typed) => COLOURS.filter(({ key }) => typed[key].trim() !== '').length

/** The dark selection colour worked out from the light one: itself where it stands out on the dark page, else its nearest shade that does. */
function derivedDarkHighlight(lightHighlight: string, darkSurfaces: BrandSurfaces | null | undefined): string | null {
  const value = lightHighlight.trim().toLowerCase()
  if (!HEX.test(value)) return null
  const page = paletteFor('dark', darkSurfaces ?? {}).background
  return accentReads(value, page) === false ? readableShade(value, page) : value
}

const anySet = (typed: Typed) => COLOURS.some(({ key }) => typed[key].trim() !== '')

/** The page and text colours the server judges an unset one by, per mode. */
const CHECK_DEFAULTS: Record<BrandMode, { page: string; text: string }> = {
  light: { page: '#ffffff', text: '#18181b' },
  dark: { page: '#0a0a0a', text: '#fafafa' },
}

type Problem = { key: SurfaceKey; text: string }

/**
 * The first colour that isn't one, or text that doesn't read on what it sits on, as the server checks
 * them: the text and secondary text on the page, panels and subtle fill, the sidebar text on the
 * sidebar. `null` when all is well.
 */
function colourProblem(typed: Typed, mode: BrandMode, t: Translate): Problem | null {
  for (const { key } of COLOURS) {
    const value = typed[key].trim()
    if (value !== '' && !HEX.test(value)) return { key, text: t('admin.brand.accentInvalid') }
  }
  const set = (key: SurfaceKey) => typed[key].trim().toLowerCase()
  const content = [set('background') || CHECK_DEFAULTS[mode].page, set('card'), set('muted')]
  const checks: Array<{ key: SurfaceKey; colour: string; on: string[] }> = [
    { key: 'foreground', colour: set('foreground') || CHECK_DEFAULTS[mode].text, on: content },
    { key: 'mutedForeground', colour: set('mutedForeground'), on: content },
    // Unset sidebar text fails only because of the sidebar picked, so it is said there.
    { key: set('sidebarForeground') ? 'sidebarForeground' : 'sidebar', colour: set('sidebarForeground') || CHECK_DEFAULTS[mode].text, on: [set('sidebar')] },
  ]
  for (const check of checks) {
    if (check.colour === '') continue
    const faint = check.on.find((surface) => surface !== '' && contrast(check.colour, surface) < MIN_TEXT_CONTRAST)
    if (faint !== undefined) return { key: check.key, text: t('admin.brand.textFaint', { surface: faint }) }
  }
  return null
}

/** A refusal and where it shows: a field's name as the server names it ('name', 'icon', 'surfacesLight.foreground', 'users'), or 'form'. */
type Refusal = { field: string; text: string }

/** The design's fields a refusal is shown beside; any other shows above the form. */
const DESIGN_FIELDS = ['language', 'name', 'accent', 'accentDark', 'logo', 'logoDark', 'mark', 'markDark', 'icon', 'favicon', 'logoHeight']

/** Where the server's refusal of the design belongs: the field it names, the name when it is taken, else the form. */
function designRefusal(err: unknown): string {
  if (!(err instanceof ApiError)) return 'form'
  if (err.code === 'brand_name_taken') return 'name'
  const field = err.field ?? ''
  if (DESIGN_FIELDS.includes(field)) return field
  if (COLOURS.some(({ key }) => field === `surfaces.${key}` || field === `surfacesLight.${key}`)) return field
  if (field === 'surfaces.logoBackground' || field === 'surfacesLight.logoBackground') return field
  return 'form'
}

/** Where the server's refusal of what the brand applies to belongs: its list, else under the lists. */
function assignmentRefusal(err: unknown): string {
  const field = err instanceof ApiError ? err.field : undefined
  return field === 'hosts' || field === 'domains' || field === 'users' ? field : 'assignments'
}

/** The server's refusal of one of a mode's colours, placed as the client's own check would place it. */
function serverColourProblem(error: Refusal | null, prefix: 'surfaces' | 'surfacesLight', typed: Typed): Problem | null {
  if (error === null || !error.field.startsWith(`${prefix}.`)) return null
  const key = error.field.slice(prefix.length + 1)
  const found = COLOURS.find((colour) => colour.key === key)
  if (found === undefined) return null
  if (found.key === 'sidebarForeground' && typed.sidebarForeground.trim() === '') return { key: 'sidebar', text: error.text }
  return { key: found.key, text: error.text }
}

type FileKey = 'logo' | 'logoDark' | 'mark' | 'markDark' | 'icon' | 'favicon'

const FILE_KEYS: readonly FileKey[] = ['logo', 'logoDark', 'mark', 'markDark', 'icon', 'favicon']

/** The page of the preview that shows each file. */
const FILE_PAGE: Record<FileKey, PreviewPage> = { logo: 'signIn', logoDark: 'signIn', mark: 'webmail', markDark: 'webmail', icon: 'tab', favicon: 'tab' }

/** A copied brand's stored file, fetched so it can be sent with the copy. */
async function storedFile(url: string, name: string): Promise<File> {
  const response = await fetch(url)
  if (!response.ok) throw new Error(`${response.status}`)
  const blob = await response.blob()
  return new File([blob], name, { type: blob.type })
}

/** The first of a fallback chain that is there, with its name. */
function firstOf(chain: Array<[string | null, string]>, last: string): { url: string | null; label: string } {
  const found = chain.find(([url]) => url !== null)
  return found === undefined ? { url: null, label: last } : { url: found[0], label: found[1] }
}

/**
 * A brand's page: its name as the title with the brand's menu; who it is (name, the logo group of full
 * logo, mark and app icons, light beside dark, the accent) and what it applies to; then custom colours and
 * the language, folded; and the preview beside it (above it, folded, on a narrow screen), which follows the
 * mode and file last edited. A new brand is made on Save, given what it applies to, and opens on its own
 * page.
 */
function BrandForm({
  brand,
  copy,
  brands,
  page,
  onSaved,
}: {
  brand: AdminBrand | null
  /** The brand a new one starts as a copy of. */
  copy: AdminBrand | null
  brands: readonly AdminBrand[]
  /** The part shown, or `null` for every part (a new brand). */
  page: BrandPage | null
  onSaved: () => void
}) {
  const t = useT()
  const id = useId()
  const formId = `${id}-form`
  const notify = useNotify()
  const navigate = useNavigate()
  const offlineReason = useOfflineReason()
  const base = brand ?? copy

  const [name, setName] = useState(brand?.name ?? (copy === null ? '' : t('admin.brands.copyName', { name: copy.name })))
  const [accent, setAccent] = useState(base?.accent ?? '')
  // A stored dark accent that is the readable shade the editor works out is shown as automatic, so it follows the accent.
  const [accentDark, setAccentDark] = useState(() => (base === null || base.accentDark === derivedDarkAccent(base.accent ?? '', base.surfaces) ? '' : (base.accentDark ?? '')))
  const [language, setLanguage] = useState(base?.language ?? NO_LANGUAGE)
  const [light, setLight] = useState<Typed>(() => typedFrom(base?.surfacesLight))
  // A stored dark selection colour that is the one worked out from the light one shows as automatic.
  const [dark, setDark] = useState<Typed>(() => {
    const typed = typedFrom(base?.surfaces)
    return typed.highlight !== '' && typed.highlight === derivedDarkHighlight(base?.surfacesLight?.highlight ?? '', base?.surfaces) ? { ...typed, highlight: '' } : typed
  })
  const [logoBackground, setLogoBackground] = useState(base?.surfacesLight?.logoBackground ?? '')
  const [logoBackgroundDark, setLogoBackgroundDark] = useState(base?.surfaces?.logoBackground ?? '')
  const [logoHeight, setLogoHeight] = useState(base === null ? NEW_LOGO_HEIGHT : (base.logoHeight ?? LOGO_HEIGHT.stored))
  const [files, setFiles] = useState<Record<FileKey, FileChoice>>({ logo: NO_CHOICE, logoDark: NO_CHOICE, mark: NO_CHOICE, markDark: NO_CHOICE, icon: NO_CHOICE, favicon: NO_CHOICE })
  const initialAssignments: AdminBrandAssignments = { hosts: brand?.hosts ?? [], domains: brand?.domains ?? [], users: brand?.users ?? [] }
  const [assignments, setAssignments] = useState<AdminBrandAssignments>(initialAssignments)
  const [error, setError] = useState<Refusal | null>(null)
  const [busy, setBusy] = useState(false)
  // A new brand made by a Save whose assignments then failed: the next Save changes it rather than making another.
  const [madeId, setMadeId] = useState<string | null>(null)
  const [more, setMore] = useState({ logo: false, colours: false })
  const shows = (part: BrandPage) => page === null || page === part
  // Custom chosen on a brand that has none yet: its colours show under Background, ready for the first.
  const [customShown, setCustomShown] = useState(false)
  const [previewMode, setPreviewMode] = useState<BrandMode>('light')
  const [previewPage, setPreviewPage] = useState<PreviewPage>('webmail')
  const [previewOpen, setPreviewOpen] = useState(false)
  const [previewShown, setPreviewShown] = useState(false)
  const [leaveTo, setLeaveTo] = useState<string | null>(null)
  const [deleting, setDeleting] = useState(false)
  const [resetting, setResetting] = useState<BrandMode | null>(null)
  // A look chosen over colours of the admin's own, waiting for the go-ahead to replace them.
  const [replacingWith, setReplacingWith] = useState<BackgroundLook | null>(null)

  const design = JSON.stringify({ name, accent, accentDark, language, light, dark, logoBackground, logoBackgroundDark, logoHeight, files: Object.values(files).map((choice) => [choice.file?.name ?? null, choice.file?.size ?? 0, choice.remove]) })
  const [initialDesign] = useState(design)
  const designDirty = design !== initialDesign
  const assignmentsDirty = JSON.stringify(assignments) !== JSON.stringify(initialAssignments)
  // A copy isn't kept until saved, even untouched.
  const dirty = designDirty || assignmentsDirty || (brand === null && copy !== null)
  // The brand's own pages are one form: moving between them keeps what is typed.
  useLeaveGuard(dirty && !busy, (to) => (brand !== null && to.split(/[?#]/)[0]!.startsWith(brandPath(brand.id)) ? void navigate(to) : setLeaveTo(to)))

  const picked: Record<FileKey, string | null> = {
    logo: useFileUrl(files.logo.file),
    logoDark: useFileUrl(files.logoDark.file),
    mark: useFileUrl(files.mark.file),
    markDark: useFileUrl(files.markDark.file),
    icon: useFileUrl(files.icon.file),
    favicon: useFileUrl(files.favicon.file),
  }
  const stored: Record<FileKey, string | null> = {
    logo: base?.logoUrl ?? null,
    logoDark: base?.logoDarkUrl ?? null,
    mark: base?.markUrl ?? null,
    markDark: base?.markDarkUrl ?? null,
    icon: base?.iconUrl ?? null,
    favicon: base?.faviconUrl ?? null,
  }
  const shown = (key: FileKey) => picked[key] ?? (files[key].remove ? null : stored[key])
  const logoUrl = shown('logo')
  const logoDarkUrl = shown('logoDark')
  const iconUrl = shown('icon')

  // What shows where a file is missing, as the apps fall back: the server works out the same chains.
  const fallbacks: Record<FileKey, { url: string | null; label: string }> = {
    logo: firstOf([], t('admin.brand.fallback.name')),
    logoDark: firstOf([[logoUrl, t('admin.brand.fallback.lightLogo')]], t('admin.brand.fallback.name')),
    mark: firstOf(
      [
        [iconUrl, t('admin.brand.fallback.appIcon')],
        [logoUrl, t('admin.brand.fallback.fullLogo')],
      ],
      t('admin.brand.fallback.letter'),
    ),
    markDark: firstOf(
      [
        [shown('mark'), t('admin.brand.fallback.lightMark')],
        [iconUrl, t('admin.brand.fallback.appIcon')],
        [logoDarkUrl, t('admin.brand.fallback.darkLogo')],
        [logoUrl, t('admin.brand.fallback.fullLogo')],
      ],
      t('admin.brand.fallback.letter'),
    ),
    icon: firstOf([], t('admin.brand.fallback.default')),
    favicon: firstOf([[iconUrl, t('admin.brand.fallback.appIcon')]], t('admin.brand.fallback.default')),
  }
  const markLight = shown('mark') ?? fallbacks.mark.url
  const markDark = shown('markDark') ?? fallbacks.markDark.url

  const logoSize = useShownSize(logoUrl)
  const logoDarkSize = useShownSize(logoDarkUrl)
  const markSize = useShownSize(shown('mark'))
  const markDarkSize = useShownSize(shown('markDark'))
  const cropped = (size: { width: number; height: number } | null) =>
    size !== null && size.height > 0 && (size.width / size.height) * logoHeight > LOGO_MAX_WIDTH ? [t('admin.brand.cropped', { count: LOGO_MAX_WIDTH })] : []
  const notSquare = (size: { width: number; height: number } | null) => (size !== null && size.width !== size.height ? [t('admin.brand.notSquare')] : [])

  const lightProblem = colourProblem(light, 'light', t) ?? serverColourProblem(error, 'surfacesLight', light)
  const darkProblem = colourProblem(dark, 'dark', t) ?? serverColourProblem(error, 'surfaces', dark)
  const fieldError = (field: string) => (error?.field === field ? error.text : null)
  const clearError = (field: string) => {
    if (error !== null && (error.field === field || error.field.startsWith(`${field}.`))) setError(null)
  }

  const lightPage = paletteFor('light', surfacesFrom(light)).background
  const darkPage = paletteFor('dark', surfacesFrom(dark)).background
  const autoDarkHighlight = dark.highlight.trim() === '' ? derivedDarkHighlight(light.highlight, surfacesFrom(dark)) : null
  /** The dark colours as saved and drawn: the selection colour worked out when none is typed. */
  const darkSurfaces = (logo = '') => ({ ...surfacesFrom(dark, logo), ...(autoDarkHighlight === null ? {} : { highlight: autoDarkHighlight }) })
  const lightAccentReads = accentReads(accent, lightPage)
  const lightPlate = plateColour(logoBackground)
  const darkPlate = plateColour(logoBackgroundDark.trim() || logoBackground)
  const look = lookOf(light, dark, accent)
  // What each section's More options holds that is set, counted on its toggle so nothing set is out of mind.
  const logoMoreSet = [shown('logoDark'), shown('mark'), shown('markDark'), shown('favicon'), plateColour(logoBackground), plateColour(logoBackgroundDark)].filter((value) => value !== null).length
  const autoDark = derivedDarkAccent(accent, surfacesFrom(dark))
  const darkAccent = accentDark.trim() || autoDark || accent
  // Only a dark accent typed here can be too faint: the automatic one never is.
  const darkAccentFaint = accentDark.trim() !== '' && accentReads(accentDark, darkPage) === false

  const coloursMoreSet = [accentDark, light.highlight, dark.highlight].filter((value) => value.trim() !== '').length

  /** The colours of a look, keeping each mode's highlight as the admin set it. */
  function applyLook(next: BackgroundLook, forAccent = accent) {
    setCustomShown(false)
    const typed = (mode: BrandMode, previous: Typed): Typed => ({ ...NO_COLOURS, ...lookColours(next, mode, forAccent), highlight: previous.highlight })
    setLight((previous) => typed('light', previous))
    setDark((previous) => typed('dark', previous))
    clearError('surfaces')
    clearError('surfacesLight')
  }

  function chooseLook(next: BackgroundLook) {
    if (look === null && (anySet(light) || anySet(dark))) setReplacingWith(next)
    else applyLook(next)
  }

  function changeAccent(value: string) {
    // Tinted tones follow the accent they were made from.
    if (look === 'tinted' && HEX.test(value.trim())) applyLook('tinted', value)
    setAccent(value)
    clearError('accent')
    editing('light')
  }

  /** Opens the fold a field is in and puts the focus there, once it is drawn. */
  function reveal(field: string) {
    if (brand !== null && page !== null && pageOf(field) !== page) void navigate(brandPath(brand.id, pageOf(field)))
    const section = ['logoDark', 'mark', 'markDark', 'favicon', 'logoHeight'].includes(field) || field.endsWith('.logoBackground') ? 'logo' : field === 'accentDark' || field.endsWith('.highlight') ? 'colours' : null
    if (section !== null) setMore((previous) => ({ ...previous, [section]: true }))
    else if (field.startsWith('surfaces')) setCustomShown(true)
    const target: Record<string, string> = {
      name: `${id}-name`,
      accent: `${id}-accent`,
      accentDark: `${id}-accent-dark`,
      language: `${id}-language`,
      logoHeight: `${id}-logo-height`,
      hosts: `${id}-hosts`,
      domains: `${id}-domains`,
      users: `${id}-users`,
    }
    for (const key of FILE_KEYS) target[key] = `${id}-${key}-choose`
    const colour = /^(surfaces|surfacesLight)\.(\w+)$/.exec(field)
    const at = colour === null ? target[field] : `${id}-${colour[1] === 'surfaces' ? 'dark' : 'light'}-${colour[2]}`
    if (at !== undefined) requestAnimationFrame(() => document.getElementById(at)?.focus())
  }

  function refuse(refusal: Refusal) {
    setError(refusal)
    reveal(refusal.field)
  }

  /** The preview shows the mode just edited. */
  const editing = (mode: BrandMode) => setPreviewMode(mode)

  async function filesToSend(): Promise<AdminBrandFiles> {
    const out: AdminBrandFiles = {}
    for (const key of FILE_KEYS) {
      const choice = files[key]
      const at = stored[key]
      if (choice.file !== null) out[key] = choice.file
      else if (brand === null && madeId === null && copy !== null && !choice.remove && at !== null) out[key] = await storedFile(at, key)
    }
    return out
  }

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const trimmed = name.trim()
    if (trimmed === '' || trimmed.length > 64) return refuse({ field: 'name', text: t('admin.brands.nameNeeded') })
    if (accent.trim() !== '' && !HEX.test(accent.trim())) return refuse({ field: 'accent', text: t('admin.brand.accentInvalid') })
    if (accentDark.trim() !== '' && !HEX.test(accentDark.trim())) return refuse({ field: 'accentDark', text: t('admin.brand.accentInvalid') })
    if (logoBackground.trim() !== '' && !HEX.test(logoBackground.trim())) return refuse({ field: 'surfacesLight.logoBackground', text: t('admin.brand.accentInvalid') })
    if (logoBackgroundDark.trim() !== '' && !HEX.test(logoBackgroundDark.trim())) return refuse({ field: 'surfaces.logoBackground', text: t('admin.brand.accentInvalid') })
    // The colours say what's wrong beside themselves; Save opens them there.
    if (lightProblem !== null) return reveal(`surfacesLight.${lightProblem.key}`)
    if (darkProblem !== null) return reveal(`surfaces.${darkProblem.key}`)

    const startedAt = Date.now()
    setBusy(true)
    setError(null)
    const dropped = (key: FileKey) => files[key].remove && files[key].file === null
    const fields: AdminBrandFields = {
      name: trimmed,
      accent: accent.trim(),
      accentDark: accentDark.trim() || (autoDark ?? ''),
      radius: base?.radius ?? undefined,
      language: language === NO_LANGUAGE ? '' : language,
      logoHeight,
      surfaces: darkSurfaces(logoBackgroundDark),
      surfacesLight: surfacesFrom(light, logoBackground),
      removeLogo: dropped('logo'),
      removeLogoDark: dropped('logoDark'),
      removeMark: dropped('mark'),
      removeMarkDark: dropped('markDark'),
      removeIcon: dropped('icon'),
      removeFavicon: dropped('favicon'),
    }
    let brandId = brand?.id ?? madeId
    try {
      try {
        if (brandId === null) {
          const made = await createBrand(fields, await filesToSend())
          brandId = made.id
          setMadeId(made.id)
        } else if (designDirty || madeId !== null) {
          await updateBrand(brandId, fields, await filesToSend())
        }
      } catch (err) {
        refuse({ field: designRefusal(err), text: adminErrorText(err, 'admin.brand.saveFailed') })
        return
      }
      const anyAssigned = assignments.hosts.length + assignments.domains.length + assignments.users.length > 0
      if (assignmentsDirty || (brand === null && anyAssigned)) {
        try {
          await setBrandAssignments(brandId, assignments)
        } catch (err) {
          refuse({ field: assignmentRefusal(err), text: adminErrorText(err, 'admin.brand.saveFailed') })
          return
        }
      }
      notify({ tone: 'success', text: t('admin.brand.saved'), startedAt })
      onSaved()
      if (brand === null) void navigate(brandPath(brandId), { replace: true })
    } finally {
      setBusy(false)
    }
  }

  function setFile(key: FileKey, choice: FileChoice) {
    setFiles((previous) => ({ ...previous, [key]: choice }))
    if (choice.error === null) clearError(key)
    editing(key.endsWith('Dark') ? 'dark' : 'light')
  }

  /** A file taken: the preview turns to the page that shows it, and opens on a narrow screen the first time. */
  function filePicked(key: FileKey) {
    setPreviewPage(FILE_PAGE[key])
    if (!previewShown) {
      setPreviewShown(true)
      setPreviewOpen(true)
    }
  }

  const tile = (key: FileKey, props: { kind: BrandFileKind; caption: string; captionHidden?: boolean; ruleShown?: boolean; file: TranslationKey; mode: BrandMode; notes?: string[] }) => (
    <FileTile
      id={`${id}-${key}`}
      kind={props.kind}
      caption={props.caption}
      captionHidden={props.captionHidden}
      ruleShown={props.ruleShown}
      fileName={t(props.file)}
      storedUrl={stored[key]}
      choice={files[key]}
      page={props.mode === 'dark' ? darkPage : lightPage}
      plate={props.kind === 'logo' || props.kind === 'mark' ? (props.mode === 'dark' ? darkPlate : lightPlate) : null}
      logoHeight={logoHeight}
      fallback={fallbacks[key]}
      notes={props.notes}
      error={fieldError(key)}
      onChoice={(choice) => setFile(key, choice)}
      onPicked={() => filePicked(key)}
    />
  )

  const languageChoices = [
    { value: NO_LANGUAGE, label: t('admin.brand.noLanguage') },
    ...languages.map((item) => ({ value: item.code, label: item.name })),
    // A stored code this build doesn't ship still shows, so saving doesn't drop it unseen.
    ...(language !== NO_LANGUAGE && !languages.some((item) => item.code === language) ? [{ value: language, label: language }] : []),
  ]
  const title = name.trim() || brand?.name || t('admin.brands.new')
  const lightLabel = t('admin.brand.light')
  const darkLabel = t('admin.brand.dark')

  const preview = (where: string) => (
    <BrandPreviewPanel
      id={`${id}-${where}`}
      titled={where === 'wide'}
      page={previewPage}
      onPage={setPreviewPage}
      mode={previewMode}
      onMode={setPreviewMode}
      name={name.trim() || t('admin.brands.new')}
      logoUrl={previewMode === 'dark' ? (logoDarkUrl ?? logoUrl) : logoUrl}
      markUrl={previewMode === 'dark' ? markDark : markLight}
      tabIconUrl={shown('favicon') ?? iconUrl ?? '/favicon.svg'}
      logoHeight={logoHeight}
      logoBackground={previewMode === 'dark' ? darkPlate : lightPlate}
      radius={base?.radius ?? DEFAULT_RADIUS}
      accent={previewMode === 'dark' ? darkAccent : accent}
      surfaces={previewMode === 'dark' ? darkSurfaces() : surfacesFrom(light)}
      problem={previewMode === 'dark' ? darkProblem : lightProblem}
    />
  )

  /** Two columns, Light and Dark, under a row's name; one under the other on a narrow screen. */
  const pair = (rowId: string, rowTitle: string, lightField: ReactNode, darkField: ReactNode) => (
    <div role="group" aria-labelledby={`${rowId}-title`} className="flex flex-col gap-2">
      <h3 id={`${rowId}-title`} className="text-sm font-medium">
        {rowTitle}
      </h3>
      <div className="grid gap-3 @md:grid-cols-2">
        <div className="flex min-w-0 flex-col gap-1.5">
          <span className="text-xs font-medium text-muted-foreground">{lightLabel}</span>
          {lightField}
        </div>
        <div className="flex min-w-0 flex-col gap-1.5">
          <span className="text-xs font-medium text-muted-foreground">{darkLabel}</span>
          {darkField}
        </div>
      </div>
    </div>
  )

  return (
    <div className="flex w-full max-w-6xl flex-col gap-6">
      <PageHeader title={title}>
        {brand !== null && (
          <RowMenu label={t('admin.actionsFor', { name: brand.name })}>
            <DropdownMenuItem onClick={() => void navigate('/brands/new', { state: { copyOf: brand.id } })}>{t('admin.brands.duplicate')}</DropdownMenuItem>
            <DropdownMenuSeparator />
            <DropdownMenuItem variant="destructive" onClick={() => setDeleting(true)}>
              {t('admin.brands.deleteMenu')}
            </DropdownMenuItem>
          </RowMenu>
        )}
      </PageHeader>

      {page !== 'emails' && (
      <div className="@container">
        <div className="grid items-start gap-8 @4xl:grid-cols-[minmax(0,1fr)_minmax(18rem,22rem)]">
          <div className="flex min-w-0 flex-col gap-4">
            {/* On a narrow screen the preview waits, folded, above the form; the first file picked opens it. */}
            <div className="@4xl:hidden">
              <FoldCard id={`${id}-preview-fold`} title={t('admin.brand.preview')} open={previewOpen} onOpenChange={setPreviewOpen}>
                {preview('narrow')}
              </FoldCard>
            </div>

            <form id={formId} noValidate className="flex flex-col gap-10" onSubmit={(event) => void handleSubmit(event)}>
              {error?.field === 'form' && <Notice tone="danger">{error.text}</Notice>}

              {shows('') && (
              <BrandCard id={`${id}-identity`} title={t('admin.brands.identity')}>
                <div className="flex max-w-sm flex-col gap-1.5">
                  <Label htmlFor={`${id}-name`}>{t('admin.brand.name')}</Label>
                  <Input
                    id={`${id}-name`}
                    required
                    maxLength={64}
                    autoComplete="off"
                    value={name}
                    aria-invalid={error?.field === 'name' || undefined}
                    aria-describedby={error?.field === 'name' ? `${id}-name-error` : undefined}
                    onChange={(event) => {
                      setName(event.target.value)
                      clearError('name')
                    }}
                  />
                  {error?.field === 'name' && (
                    <p id={`${id}-name-error`} role="alert" className="text-sm text-destructive">
                      {error.text}
                    </p>
                  )}
                </div>
                {brand !== null && (
                  <Facts
                    items={[
                      {
                        label: t('admin.page.usedBy'),
                        value: (
                          <Link to={brandPath(brand.id, 'used-by')} className="underline-offset-4 hover:underline">
                            <AppliesTo brand={brand} />
                          </Link>
                        ),
                      },
                    ]}
                  />
                )}
              </BrandCard>
              )}

              {shows('logo') && (
              <BrandCard id={`${id}-logo`} title={t('admin.page.logoAndIcons')}>
                <FileRow id={`${id}-files`} title={t('admin.brand.logoAndIcon')}>
                  {tile('logo', { kind: 'logo', caption: t('admin.brand.logo'), file: 'admin.brand.file.logo', mode: 'light', notes: cropped(logoSize), ruleShown: true })}
                  {tile('icon', { kind: 'icon', caption: t('admin.brand.icon'), file: 'admin.brand.file.icon', mode: 'light', ruleShown: true })}
                </FileRow>
                  <LogoHeight
                    disabled={logoUrl === null && logoDarkUrl === null}
                    id={`${id}-logo-height`}
                    value={logoHeight}
                    error={fieldError('logoHeight')}
                    onChange={(value) => {
                      setLogoHeight(value)
                      clearError('logoHeight')
                    }}
                  />
                <MoreOptions id={`${id}-logo-more`} open={more.logo} onOpenChange={(open) => setMore((previous) => ({ ...previous, logo: open }))} count={logoMoreSet}>
                  <FileRow id={`${id}-dark-logo`} title={t('admin.brand.darkLogo')} rule={t('admin.brand.logoHint')}>
                    {tile('logoDark', {
                      kind: 'logo',
                      caption: t('admin.brand.darkLogo'),
                      captionHidden: true,
                      file: 'admin.brand.file.logoDark',
                      mode: 'dark',
                      notes: [...cropped(logoDarkSize), ...(logoDarkUrl !== null && logoUrl === null ? [t('admin.brand.noLightLogo')] : [])],
                    })}
                  </FileRow>
                  {pair(
                    `${id}-plate`,
                    t('admin.brand.logoBackground'),
                    <ColourField
                      id={`${id}-light-logoBackground`}
                      label={t('admin.brand.logoBackgroundLight')}
                      labelHidden
                      pickerLabel={t('admin.brand.logoBackgroundPicker')}
                      resetLabel={t('admin.brand.resetLogoBackground')}
                      value={logoBackground}
                      fallback={lightPage}
                      placeholder={t('admin.brand.noLogoBackground')}
                      error={fieldError('surfacesLight.logoBackground')}
                      onChange={(value) => {
                        setLogoBackground(value)
                        clearError('surfacesLight.logoBackground')
                        editing('light')
                      }}
                    />,
                    <ColourField
                      id={`${id}-dark-logoBackground`}
                      label={t('admin.brand.logoBackgroundDark')}
                      labelHidden
                      pickerLabel={t('admin.brand.logoBackgroundPickerDark')}
                      resetLabel={t('admin.brand.resetLogoBackgroundDark')}
                      value={logoBackgroundDark}
                      fallback={plateColour(logoBackground) ?? darkPage}
                      placeholder={t('admin.brand.sameAsLight')}
                      error={fieldError('surfaces.logoBackground')}
                      onChange={(value) => {
                        setLogoBackgroundDark(value)
                        clearError('surfaces.logoBackground')
                        editing('dark')
                      }}
                    />,
                  )}
                  <FileRow id={`${id}-mark`} title={t('admin.brand.mark')} rule={t('admin.brand.markRule')}>
                    {tile('mark', { kind: 'mark', caption: lightLabel, file: 'admin.brand.file.mark', mode: 'light', notes: notSquare(markSize) })}
                    {tile('markDark', { kind: 'mark', caption: darkLabel, file: 'admin.brand.file.markDark', mode: 'dark', notes: notSquare(markDarkSize) })}
                  </FileRow>
                  <FileRow id={`${id}-tab`} title={t('admin.brand.tabIcon')} rule={t('admin.brand.faviconRule')}>
                    {tile('favicon', { kind: 'favicon', caption: t('admin.brand.tabIcon'), captionHidden: true, file: 'admin.brand.file.favicon', mode: 'light' })}
                  </FileRow>
                </MoreOptions>
              </BrandCard>
              )}

              {shows('colours') && (
              <BrandCard id={`${id}-colours`} title={t('admin.brands.colours')}>
                <div className="flex max-w-sm flex-col gap-1.5">
                  <Label htmlFor={`${id}-accent`}>{t('admin.brand.accent')}</Label>
                  <ColourField
                    id={`${id}-accent`}
                    label={t('admin.brand.accent')}
                    labelHidden
                    pickerLabel={t('admin.brand.accentPicker')}
                    resetLabel={t('admin.brand.resetAccent')}
                    value={accent}
                    fallback={DEFAULT_SURFACES.light.highlight}
                    error={fieldError('accent')}
                    onChange={changeAccent}
                  />
                  {lightAccentReads === false && <ShadeFix text={t('admin.brand.tooFaint')} shade={readableShade(accent, lightPage)} onUse={changeAccent} />}
                </div>

                <div className="flex flex-col gap-1.5">
                  <span id={`${id}-look-label`} className="text-sm font-medium">
                    {t('admin.brand.background')}
                  </span>
                  <div className="flex flex-wrap items-center gap-2">
                    <Segmented
                      labelledBy={`${id}-look-label`}
                      value={look ?? 'custom'}
                      options={[
                        { value: 'neutral', label: t('admin.brand.look.neutral') },
                        { value: 'warm', label: t('admin.brand.look.warm') },
                        { value: 'tinted', label: t('admin.brand.look.tinted') },
                        { value: 'custom', label: t('admin.brand.look.custom') },
                      ]}
                      onChange={(value) => {
                        // Custom shows the colours; it changes nothing until one is edited.
                        if (value === 'custom') setCustomShown(true)
                        else chooseLook(value)
                      }}
                    />
                  </div>
                </div>
                {(look === null || customShown) && (
                <div role="group" aria-labelledby={`${id}-colours-title`} className="flex flex-col gap-3">
                  <h3 id={`${id}-colours-title`} className="text-sm font-medium">
                    {t('admin.brands.customColours')}
                  </h3>
                <div role="table" aria-label={t('admin.brands.customColours')} className="flex flex-col gap-3">
                  <div role="row" className="grid grid-cols-[minmax(0,7rem)_minmax(0,1fr)_minmax(0,1fr)] items-end gap-3">
                    <span role="columnheader">
                      <span className="sr-only">{t('admin.brand.colour')}</span>
                    </span>
                    {(['light', 'dark'] as const).map((mode) => (
                      <span key={mode} role="columnheader" className="flex flex-wrap items-center justify-between gap-1 text-xs font-medium text-muted-foreground">
                        {mode === 'light' ? lightLabel : darkLabel}
                        <Button type="button" variant="ghost" size="xs" disabled={setCount(mode === 'light' ? light : dark) === 0} onClick={() => setResetting(mode)}>
                          {t(mode === 'light' ? 'admin.brand.resetLight' : 'admin.brand.resetDark')}
                        </Button>
                      </span>
                    ))}
                  </div>
                  {COLOURS.filter(({ key }) => key !== 'highlight').map(({ key, label }) => {
                    const colour = t(label)
                    return (
                      <div key={key} role="row" className="grid grid-cols-[minmax(0,7rem)_minmax(0,1fr)_minmax(0,1fr)] items-start gap-3">
                        <span role="rowheader" className="pt-1.5 text-sm">
                          {colour}
                        </span>
                        {(['light', 'dark'] as const).map((mode) => {
                          const typed = mode === 'light' ? light : dark
                          const problem = mode === 'light' ? lightProblem : darkProblem
                          return (
                            <div key={mode} role="cell" className="min-w-0">
                              <ColourField
                                id={`${id}-${mode}-${key}`}
                                label={t(mode === 'light' ? 'admin.brand.colourLight' : 'admin.brand.colourDark', { colour })}
                                labelHidden
                                pickerLabel={t(mode === 'light' ? 'admin.brand.colourPickerLight' : 'admin.brand.colourPickerDark', { colour })}
                                resetLabel={t('admin.brand.resetColour', { colour })}
                                value={typed[key]}
                                fallback={DEFAULT_SURFACES[mode][key]}
                                error={problem?.key === key ? problem.text : null}
                                onChange={(value) => {
                                  ;(mode === 'light' ? setLight : setDark)((previous) => ({ ...previous, [key]: value }))
                                  clearError(mode === 'light' ? 'surfacesLight' : 'surfaces')
                                  editing(mode)
                                }}
                              />
                            </div>
                          )
                        })}
                      </div>
                    )
                  })}
                </div>
                </div>
                )}
                <MoreOptions id={`${id}-colours-more`} open={more.colours} onOpenChange={(open) => setMore((previous) => ({ ...previous, colours: open }))} count={coloursMoreSet}>
                  <div className="flex max-w-sm flex-col gap-1.5">
                    <Label htmlFor={`${id}-accent-dark`}>{t('admin.brand.accentDark')}</Label>
                    <ColourField
                      id={`${id}-accent-dark`}
                      label={t('admin.brand.accentDark')}
                      labelHidden
                      pickerLabel={t('admin.brand.accentPickerDark')}
                      resetLabel={t('admin.brand.resetAccentDark')}
                      value={accentDark}
                      fallback={autoDark ?? (HEX.test(accent.trim()) ? accent.trim().toLowerCase() : DEFAULT_SURFACES.dark.highlight)}
                      placeholder={t('admin.brand.automatic')}
                      error={fieldError('accentDark')}
                      onChange={(value) => {
                        setAccentDark(value)
                        clearError('accentDark')
                        editing('dark')
                      }}
                    />
                    {darkAccentFaint && (
                      <ShadeFix
                        text={t('admin.brand.tooFaint')}
                        shade={readableShade(accentDark, darkPage)}
                        onUse={(shade) => {
                          setAccentDark(shade)
                          clearError('accentDark')
                          editing('dark')
                        }}
                      />
                    )}
                  </div>
                  {pair(
                    `${id}-highlight`,
                    t('admin.brand.colour.highlight'),
                    ...(['light', 'dark'] as const).map((mode) => (
                      <ColourField
                        key={mode}
                        id={`${id}-${mode}-highlight`}
                        label={t(mode === 'light' ? 'admin.brand.colourLight' : 'admin.brand.colourDark', { colour: t('admin.brand.colour.highlight') })}
                        labelHidden
                        pickerLabel={t(mode === 'light' ? 'admin.brand.colourPickerLight' : 'admin.brand.colourPickerDark', { colour: t('admin.brand.colour.highlight') })}
                        resetLabel={t('admin.brand.resetColour', { colour: t('admin.brand.colour.highlight') })}
                        value={(mode === 'light' ? light : dark).highlight}
                        fallback={mode === 'dark' ? (autoDarkHighlight ?? DEFAULT_SURFACES.dark.highlight) : DEFAULT_SURFACES.light.highlight}
                        placeholder={mode === 'dark' && autoDarkHighlight !== null ? t('admin.brand.automatic') : undefined}
                        error={(mode === 'light' ? lightProblem : darkProblem)?.key === 'highlight' ? ((mode === 'light' ? lightProblem : darkProblem)?.text ?? null) : null}
                        onChange={(value) => {
                          ;(mode === 'light' ? setLight : setDark)((previous) => ({ ...previous, highlight: value }))
                          clearError(mode === 'light' ? 'surfacesLight' : 'surfaces')
                          editing(mode)
                        }}
                      />
                    )) as [ReactNode, ReactNode],
                  )}
                </MoreOptions>
              </BrandCard>
              )}

              {shows('used-by') && (
              <BrandCard id={`${id}-applies`} title={t('admin.page.usedBy')}>
                <Assignments
                  brand={brand}
                  brands={brands}
                  value={assignments}
                  initial={initialAssignments}
                  disabled={busy}
                  fieldError={fieldError}
                  onChange={(next) => {
                    setAssignments(next)
                    if (error !== null && ['hosts', 'domains', 'users', 'assignments'].includes(error.field)) setError(null)
                  }}
                />
              </BrandCard>
              )}

              {shows('language') && (
              <BrandCard id={`${id}-language-card`} title={t('admin.brand.language')}>
                  <div data-group className="flex max-w-sm flex-col gap-1.5">
                    <Label htmlFor={`${id}-language`}>{t('admin.brand.language')}</Label>
                    <Select
                      value={language}
                      items={languageChoices}
                      onValueChange={(value) => {
                        setLanguage(value ?? NO_LANGUAGE)
                        clearError('language')
                      }}
                    >
                      <SelectTrigger
                        id={`${id}-language`}
                        className="w-full"
                        aria-invalid={fieldError('language') !== null || undefined}
                        aria-describedby={fieldError('language') !== null ? `${id}-language-error` : undefined}
                      >
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        {languageChoices.map((item) => (
                          <SelectItem key={item.value} value={item.value}>
                            {item.label}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                    {fieldError('language') !== null && (
                      <p id={`${id}-language-error`} role="alert" className="text-sm text-destructive">
                        {fieldError('language')}
                      </p>
                    )}
                  </div>
              </BrandCard>
              )}
              <SaveBar>
                <UnavailableIf reason={offlineReason}>
                  <Button type="submit" disabled={busy || (brand !== null && !dirty)}>
                    {busy && <Spinner data-icon="inline-start" />}
                    {busy ? t('admin.saving') : brand === null ? t('admin.brands.create') : t('admin.save')}
                  </Button>
                </UnavailableIf>
              </SaveBar>
            </form>
          </div>

          {/* On a wide screen the preview stays in view beside the form. */}
          <aside aria-label={t('admin.brand.preview')} className="sticky top-4 hidden @4xl:block">
            <Card>
              <CardContent>{preview('wide')}</CardContent>
            </Card>
          </aside>
        </div>
      </div>
      )}

      {shows('emails') && <BrandMail id={`${id}-mail`} brandId={brand?.id ?? null} unsaved={designDirty} />}

      <ConfirmDialog
        open={leaveTo !== null}
        title={t('admin.brands.discardTitle')}
        confirm={t('admin.brands.discard')}
        failed="admin.brand.saveFailed"
        onConfirm={async () => {
          const to = leaveTo
          setLeaveTo(null)
          if (to !== null) await navigate(to)
        }}
        onClose={() => setLeaveTo(null)}
      />
      <ConfirmDialog
        open={resetting !== null}
        title={t(resetting === 'dark' ? 'admin.brand.resetDarkTitle' : 'admin.brand.resetLightTitle', { count: setCount(resetting === 'dark' ? dark : light) })}
        confirm={t('admin.brand.reset')}
        failed="admin.brand.saveFailed"
        onConfirm={async () => {
          if (resetting === 'dark') {
            setDark(NO_COLOURS)
            clearError('surfaces')
          } else {
            setLight(NO_COLOURS)
            clearError('surfacesLight')
          }
          if (resetting !== null) editing(resetting)
          setResetting(null)
          await Promise.resolve()
        }}
        onClose={() => setResetting(null)}
      />
      <ConfirmDialog
        open={replacingWith !== null}
        title={t('admin.brand.replaceColoursTitle', { count: setCount(light) + setCount(dark) - (light.highlight.trim() ? 1 : 0) - (dark.highlight.trim() ? 1 : 0) })}
        confirm={t('admin.brand.replaceColours')}
        failed="admin.brand.saveFailed"
        onConfirm={async () => {
          if (replacingWith !== null) applyLook(replacingWith)
          setReplacingWith(null)
          await Promise.resolve()
        }}
        onClose={() => setReplacingWith(null)}
      />
      {brand !== null && (
        <TypeToConfirmDialog
          open={deleting}
          title={t('admin.brands.deleteTitle', { name: brand.name })}
          expected={brand.name}
          typeLabel={t('admin.brands.typeName')}
          confirm={t('admin.brands.delete')}
          failed="admin.brands.deleteFailed"
          onConfirm={async () => {
            await deleteBrand(brand.id)
            void navigate('/brands', { replace: true })
          }}
          onClose={() => setDeleting(false)}
        />
      )}
    </div>
  )
}

/** A colour too faint to be used, and the nearest shade that isn't, one click away. */
function ShadeFix({ text, shade, onUse }: { text: string; shade: string | null; onUse: (shade: string) => void }) {
  const t = useT()
  return (
    <p className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-destructive">
      {text}
      {shade !== null && (
        <Button type="button" variant="outline" size="xs" onClick={() => onUse(shade)}>
          <span aria-hidden className="size-3 rounded-sm border" style={{ background: shade }} />
          {t('admin.brand.useShade', { shade })}
        </Button>
      )}
    </p>
  )
}

/** The full logo's height where it shows whole, with the number beside it. */
function LogoHeight({ id, value, disabled, error, onChange }: { id: string; value: number; disabled: boolean; error: string | null; onChange: (value: number) => void }) {
  const t = useT()
  return (
    <div className="flex max-w-sm flex-col gap-1.5">
      <div className="flex items-baseline justify-between gap-2">
        <Label htmlFor={id}>{t('admin.brand.logoHeight')}</Label>
        <output htmlFor={id} className="text-sm tabular-nums">
          {t('admin.brand.pixels', { count: value })}
        </output>
      </div>
      <input
        id={id}
        type="range"
        min={LOGO_HEIGHT.min}
        max={LOGO_HEIGHT.max}
        step={1}
        value={value}
        disabled={disabled}
        className="w-full accent-primary disabled:opacity-50 pointer-coarse:h-11"
        aria-invalid={error !== null || undefined}
        aria-describedby={error !== null ? `${id}-error` : undefined}
        onChange={(event) => onChange(Number(event.target.value))}
      />
      {error !== null && (
        <p id={`${id}-error`} role="alert" className="text-sm text-destructive">
          {error}
        </p>
      )}
    </div>
  )
}

/**
 * The preview: a page (the webmail, sign-in, the browser tab) in Light
 * or Dark, its drawing, and in words what the drawing shows that matters (whether the accent is used
 * there, and any text that won't read), since the drawing is hidden from screen readers.
 */
function BrandPreviewPanel({
  id,
  titled,
  page: shownPage,
  onPage,
  mode,
  onMode,
  name,
  logoUrl,
  markUrl,
  tabIconUrl,
  logoHeight,
  logoBackground,
  radius,
  accent,
  surfaces,
  problem,
}: {
  id: string
  /** Shows its own heading; folded, the fold's title is the heading. */
  titled: boolean
  page: PreviewPage
  onPage: (page: PreviewPage) => void
  mode: BrandMode
  onMode: (mode: BrandMode) => void
  name: string
  logoUrl: string | null
  markUrl: string | null
  tabIconUrl: string
  logoHeight: number
  logoBackground: string | null
  radius: string
  /** The accent asked for in this mode, as typed. */
  accent: string
  surfaces: BrandSurfaces
  problem: Problem | null
}) {
  const t = useT()
  const page = paletteFor(mode, surfaces).background
  // The tab strip is the browser's own colours: the accent plays no part there.
  const reads = shownPage === 'tab' ? null : accentReads(accent, page)
  const problemLabel = problem === null ? undefined : COLOURS.find((colour) => colour.key === problem.key)?.label
  return (
    <div className="flex flex-col gap-3">
      {titled && (
        <h2 id={`${id}-title`} className="text-sm font-medium">
          {t('admin.brand.preview')}
        </h2>
      )}
      <div className="flex flex-wrap items-center gap-2">
        <Segmented
          label={t('admin.brand.preview')}
          value={shownPage}
          options={[
            { value: 'webmail', label: t('admin.brand.page.webmail') },
            { value: 'signIn', label: t('admin.brand.page.signIn') },
            { value: 'tab', label: t('admin.brand.page.tab') },
          ]}
          onChange={onPage}
        />
        <Segmented
          label={t('admin.brand.mode')}
          value={mode}
          options={[
            { value: 'light', label: t('admin.brand.light') },
            { value: 'dark', label: t('admin.brand.dark') },
          ]}
          onChange={onMode}
        />
      </div>
      <ModePreview
        page={shownPage}
        mode={mode}
        collapsed={false}
        name={name}
        logoUrl={logoUrl}
        markUrl={markUrl}
        tabIconUrl={tabIconUrl}
        logoHeight={logoHeight}
        logoBackground={logoBackground}
        radius={radius}
        accent={reads === true ? accent.trim().toLowerCase() : null}
        surfaces={surfaces}
      />
      {(reads === false || problem !== null) && (
        <ul className="flex flex-col gap-1 text-xs">
          {reads === false && <li className="text-destructive">{t('admin.brand.accentFaint')}</li>}
          {problem !== null && problemLabel !== undefined && (
            <li className="text-destructive">{t('admin.brand.problemOn', { colour: t(problemLabel), problem: problem.text })}</li>
          )}
        </ul>
      )}
    </div>
  )
}

/** What the brand applies to; saving takes each item from any brand that had it. */
function Assignments({
  brand,
  brands,
  value,
  initial,
  disabled,
  fieldError,
  onChange,
}: {
  brand: AdminBrand | null
  brands: readonly AdminBrand[]
  value: AdminBrandAssignments
  initial: AdminBrandAssignments
  disabled: boolean
  fieldError: (field: string) => string | null
  onChange: (value: AdminBrandAssignments) => void
}) {
  const t = useT()
  const domains = useDomains()
  const app = useAppInfo()
  const settings = useAdminLoad(getSettings)
  const loadUsers = useCallback(() => listUsers(), [])
  const users = useAdminLoad(loadUsers)

  // Items another brand has now, which saving moves here.
  const elsewhere = brands
    .filter((other) => other.id !== brand?.id)
    .flatMap((other) =>
      [...other.hosts, ...other.domains, ...other.users]
        .filter((item) => !initial.hosts.includes(item) && !initial.domains.includes(item) && !initial.users.includes(item))
        .filter((item) => value.hosts.includes(item) || value.domains.includes(item) || value.users.includes(item))
        .map((item) => ({ item, from: other.name })),
    )

  // The webmail's own addresses and every address a brand applies to: the hosts this install knows.
  const webmailHosts = [hostOf(app?.webmailUrl), hostOf(settings.data?.webmail.value.url)].filter((host) => host !== null)
  const hostChoices = [...new Set([...webmailHosts, ...brands.flatMap((other) => other.hosts), ...value.hosts])].sort()
  const domainChoices = [...new Set([...(domains.data ?? []).map((item) => item.domain), ...value.domains])].sort()
  const userChoices = [...new Set([...(users.data ?? []).map((item) => item.address.toLowerCase()), ...value.users])].sort()

  return (
    <>
      <PickList
        label={t('admin.brands.hosts')}
        values={value.hosts}
        choices={hostChoices}
        accepts={isHostName}
        icon={MonitorIcon}
        placeholder={t('admin.brands.hostPlaceholder')}
        error={fieldError('hosts')}
        disabled={disabled}
        onChange={(hosts) => onChange({ ...value, hosts })}
      />
      <PickList
        label={t('admin.brands.domains')}
        values={value.domains}
        choices={domainChoices}
        icon={GlobeIcon}
        placeholder={t('admin.brands.domainPlaceholder')}
        error={fieldError('domains')}
        disabled={disabled}
        onChange={(next) => onChange({ ...value, domains: next })}
      />
      <PickList
        label={t('admin.brands.users')}
        values={value.users}
        choices={userChoices}
        icon={AtSignIcon}
        placeholder={t('admin.brands.userPlaceholder')}
        error={fieldError('users')}
        disabled={disabled || users.data === null}
        onChange={(next) => onChange({ ...value, users: next })}
      />
      {users.error !== null && <p className="text-xs text-destructive">{adminErrorText(users.error, 'admin.users.loadFailed')}</p>}
      <p className="text-xs text-muted-foreground">{t('admin.brands.precedence')}</p>
      {elsewhere.length > 0 && (
        <ul className="flex flex-col gap-1 text-sm">
          {elsewhere.map((entry) => (
            <li key={entry.item} className="flex flex-wrap gap-x-2">
              <span dir="ltr" className="font-mono text-xs">
                {entry.item}
              </span>
              <span className="text-muted-foreground">{t('admin.brands.nowUses', { brand: entry.from })}</span>
            </li>
          ))}
        </ul>
      )}
      {fieldError('assignments') !== null && <Notice tone="danger">{fieldError('assignments')}</Notice>}
    </>
  )
}
