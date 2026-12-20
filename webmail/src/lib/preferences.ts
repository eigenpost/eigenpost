/**
 * The person's preferences and this
 * device's copy of them. Pure rules plus the `localStorage` copy; the
 * server sync lives in `context/preferences-provider.tsx`.
 */

import type { SearchFilters, SearchScope } from '@eigenpost/api/types'
import { isShipped } from '@/i18n'
import { inLocal, readStored, readStoredJson, writeStored } from '@/lib/stored'

export type Theme = 'light' | 'dark' | 'system'
export type Density = 'comfortable' | 'compact'
type Clock = 'locale' | '12h' | '24h'
export type TextSize = 'small' | 'default' | 'large'
type ReadingPane = 'right' | 'off'
export type Contrast = 'standard' | 'high'
export type ReduceMotion = 'system' | 'always'
/** `delay` = after `markReadSeconds`. */
type MarkRead = 'open' | 'delay' | 'manual'
export type AfterMove = 'next' | 'previous' | 'list'
type RemoteImages = 'ask' | 'always'
type PlainTextFont = 'proportional' | 'monospace'
/** `last` = the last folder opened on this device. */
type StartFolder = 'inbox' | 'last'
export type ConfirmDelete = 'always' | 'several' | 'never'
type UndoSeconds = 5 | 10 | 20
export type SwipeAction = 'none' | 'archive' | 'delete' | 'read' | 'flag'
/** What a notification names. `none` is "New mail" with the account. */
export type NotifyDetail = 'full' | 'sender' | 'none'
/** How compose writes: formatted, or plain text as before. */
type ComposeFormat = 'rich' | 'plain'
/** The expanded calendar's view. */
export type CalendarView = 'week' | 'month'
/** The day calendars start their weeks on. */
type CalendarWeekStart = 'monday' | 'sunday' | 'saturday'

export interface KnownPreferences {
  theme?: Theme
  density?: Density
  clock?: Clock
  /** CSS px, 192–320. */
  sidebarWidth?: number
  /** CSS px, 288–640. */
  listWidth?: number
  /** The right sheet's width, CSS px, 280–480. */
  sheetWidth?: number
  textSize?: TextSize
  senderPictures?: boolean
  previewLine?: boolean
  readingPane?: ReadingPane
  contrast?: Contrast
  reduceMotion?: ReduceMotion
  markRead?: MarkRead
  /** Whole seconds, 1–60. */
  markReadSeconds?: number
  afterMove?: AfterMove
  remoteImages?: RemoteImages
  recipientsExpanded?: boolean
  plainTextFont?: PlainTextFont
  startFolder?: StartFolder
  unreadCounts?: boolean
  confirmDelete?: ConfirmDelete
  undoSeconds?: UndoSeconds
  swipeLeft?: SwipeAction
  swipeRight?: SwipeAction
  shortcuts?: boolean
  composeFormat?: ComposeFormat
  /** Group replies into conversations; off is one row per message. */
  conversations?: boolean
  /** New-mail notifications, for every device of the person. */
  notifications?: boolean
  /** A short sound with each new-mail notification. */
  notifySound?: boolean
  /** A system notification while Eigenpost isn't focused. */
  notifySystem?: boolean
  /** A banner inside Eigenpost. With neither, only the tab's count shows. */
  notifyBanner?: boolean
  notifyDetail?: NotifyDetail
  /** A shipped language code. Absent: the brand's language, else the browser's. */
  language?: string
  calendarView?: CalendarView
  calendarWeekStart?: CalendarWeekStart
}

export type PreferenceField = keyof KnownPreferences

/** A document: valid known fields, plus any field this version doesn't know (kept as sent). */
export type Preferences = KnownPreferences & { [key: string]: unknown }

/** Fields to change; `null` removes one. */
export type PreferencesPatch = Record<string, unknown>

export const WIDTH_BOUNDS = {
  sidebarWidth: { min: 192, max: 320 },
  listWidth: { min: 288, max: 640 },
  sheetWidth: { min: 280, max: 480 },
} as const

export const MARK_READ_SECONDS = { min: 1, max: 60 } as const

/**
 * Values used when a field is absent (today's behaviour). `listWidth` is 448 from 1440 px wide.
 * `language` is `''` when none is chosen: then the brand and the browser decide.
 */
export const DEFAULT_PREFERENCES = {
  theme: 'system',
  density: 'comfortable',
  clock: 'locale',
  sidebarWidth: 256,
  listWidth: 384,
  sheetWidth: 320,
  textSize: 'default',
  senderPictures: true,
  previewLine: true,
  readingPane: 'right',
  contrast: 'standard',
  reduceMotion: 'system',
  markRead: 'delay',
  markReadSeconds: 1,
  afterMove: 'next',
  remoteImages: 'ask',
  recipientsExpanded: false,
  plainTextFont: 'proportional',
  startFolder: 'inbox',
  unreadCounts: true,
  confirmDelete: 'several',
  undoSeconds: 5,
  swipeLeft: 'archive',
  swipeRight: 'read',
  shortcuts: true,
  composeFormat: 'rich',
  conversations: true,
  notifications: false,
  notifySound: false,
  notifySystem: true,
  notifyBanner: false,
  notifyDetail: 'full',
  language: '',
  calendarView: 'week',
  calendarWeekStart: 'monday',
} as const satisfies Required<KnownPreferences>

const SWIPE_ACTIONS: readonly SwipeAction[] = ['none', 'archive', 'delete', 'read', 'flag']

/** Whole-number fields and their bounds (the contract's). */
const RANGES = {
} as const

type Rule = 'boolean' | 'width' | 'seconds' | 'language' | 'range' | readonly (string | number)[]

/** Each known field's rule (the contract's, same as the backend's). */
const RULES: { [K in PreferenceField]-?: Rule } = {
  theme: ['light', 'dark', 'system'],
  density: ['comfortable', 'compact'],
  clock: ['locale', '12h', '24h'],
  sidebarWidth: 'width',
  listWidth: 'width',
  sheetWidth: 'width',
  textSize: ['small', 'default', 'large'],
  senderPictures: 'boolean',
  previewLine: 'boolean',
  readingPane: ['right', 'off'],
  contrast: ['standard', 'high'],
  reduceMotion: ['system', 'always'],
  markRead: ['open', 'delay', 'manual'],
  markReadSeconds: 'seconds',
  afterMove: ['next', 'previous', 'list'],
  remoteImages: ['ask', 'always'],
  recipientsExpanded: 'boolean',
  plainTextFont: ['proportional', 'monospace'],
  startFolder: ['inbox', 'last'],
  unreadCounts: 'boolean',
  confirmDelete: ['always', 'several', 'never'],
  undoSeconds: [5, 10, 20],
  swipeLeft: SWIPE_ACTIONS,
  swipeRight: SWIPE_ACTIONS,
  shortcuts: 'boolean',
  composeFormat: ['rich', 'plain'],
  conversations: 'boolean',
  notifications: 'boolean',
  notifySound: 'boolean',
  notifySystem: 'boolean',
  notifyBanner: 'boolean',
  notifyDetail: ['full', 'sender', 'none'],
  language: 'language',
  calendarView: ['week', 'month'],
  calendarWeekStart: ['monday', 'sunday', 'saturday'],
}

export function isKnownField(key: string): key is PreferenceField {
  return Object.hasOwn(RULES, key)
}

type WidthField = keyof typeof WIDTH_BOUNDS

function isWidthField(field: PreferenceField): field is WidthField {
  return Object.hasOwn(WIDTH_BOUNDS, field)
}

function isWidth(value: unknown, field: WidthField): value is number {
  const { min, max } = WIDTH_BOUNDS[field]
  return typeof value === 'number' && Number.isInteger(value) && value >= min && value <= max
}

function isRangeField(field: PreferenceField): field is keyof typeof RANGES {
  return Object.hasOwn(RANGES, field)
}

/** Whether `value` is valid for the known `field` (the contract's rules). */
export function isValidPreference(field: PreferenceField, value: unknown): boolean {
  const rule = RULES[field]
  if (rule === 'boolean') return typeof value === 'boolean'
  if (rule === 'width') return isWidthField(field) && isWidth(value, field)
  if (rule === 'language') return typeof value === 'string' && isShipped(value)
  if (rule === 'range') {
    if (!isRangeField(field)) return false
    const { min, max } = RANGES[field]
    return typeof value === 'number' && Number.isInteger(value) && value >= min && value <= max
  }
  if (rule === 'seconds') {
    return typeof value === 'number' && Number.isInteger(value) && value >= MARK_READ_SECONDS.min && value <= MARK_READ_SECONDS.max
  }
  return (typeof value === 'string' || typeof value === 'number') && rule.includes(value)
}

/** One field per mail account: the person's own folders, in the order they chose. */
const FOLDER_ORDER_PREFIX = 'folderOrder:'

export function folderOrderKey(accountId: string): string {
  return `${FOLDER_ORDER_PREFIX}${accountId}`
}

/** The contract's rule: up to 500 distinct names of 1 to 1,000 characters. */
export function isValidFolderOrder(value: unknown): value is string[] {
  if (!Array.isArray(value) || value.length > 500) return false
  const seen = new Set<string>()
  for (const name of value) {
    if (typeof name !== 'string' || name.length === 0 || [...name].length > 1000 || seen.has(name)) return false
    seen.add(name)
  }
  return true
}

/** The folder order stored for `accountId`, or `null`. */
export function folderOrderOf(prefs: Preferences, accountId: string): string[] | null {
  const value = prefs[folderOrderKey(accountId)]
  return isValidFolderOrder(value) ? value : null
}

/** One field per mail account: the icon of the person's folders, by server name. */
const FOLDER_ICONS_PREFIX = 'folderIcons:'

/** Icon names from `lib/folder-icons.ts`; an absent folder has the plain one. */
export type StoredFolderIcons = Record<string, string>
export type FolderIconsField = `${typeof FOLDER_ICONS_PREFIX}${string}`

export function folderIconsKey(accountId: string): FolderIconsField {
  return `${FOLDER_ICONS_PREFIX}${accountId}`
}

export function isFolderIconsField(field: string): field is FolderIconsField {
  return field.startsWith(FOLDER_ICONS_PREFIX)
}

/** The contract's rule: up to 200 folder names, each with an icon's name. */
export function isValidFolderIcons(value: unknown): value is StoredFolderIcons {
  if (!isRecord(value)) return false
  const entries = Object.entries(value)
  return (
    entries.length <= 200 &&
    entries.every(([folder, icon]) => folder !== '' && [...folder].length <= 1000 && typeof icon === 'string' && /^[a-z-]{1,32}$/.test(icon))
  )
}

/** The folder icons stored for `accountId`, none when nothing is. */
export function folderIconsOf(prefs: Preferences, accountId: string): StoredFolderIcons {
  const value = prefs[folderIconsKey(accountId)]
  return isValidFolderIcons(value) ? value : {}
}

/** One field per mail account: the folders whose new mail notifies. Absent is the Inbox
 * alone; `[]` is none. */
const NOTIFY_FOLDERS_PREFIX = 'notifyFolders:'

/** What an account notifies for when it has no choice stored. */
const DEFAULT_NOTIFY_FOLDERS: readonly string[] = ['INBOX']

export function notifyFoldersKey(accountId: string): string {
  return `${NOTIFY_FOLDERS_PREFIX}${accountId}`
}

/** The contract's rule: up to 100 distinct names of 1 to 1,000 characters. */
export function isValidNotifyFolders(value: unknown): value is string[] {
  return Array.isArray(value) && value.length <= 100 && isValidFolderOrder(value)
}

/** The folders `accountId` notifies for: its stored choice, else the Inbox. */
export function notifyFoldersOf(prefs: Preferences, accountId: string): readonly string[] {
  const value = prefs[notifyFoldersKey(accountId)]
  return isValidNotifyFolders(value) ? value : DEFAULT_NOTIFY_FOLDERS
}

/** One field per account: the calendar new events go to. */
export const CALENDAR_DEFAULT_PREFIX = 'calendarDefault:'
/** One field per account: the calendars whose events don't show. */
export const CALENDAR_HIDDEN_PREFIX = 'calendarHidden:'

/** A per-account calendar field's name. */
export type CalendarAccountField = `${typeof CALENDAR_DEFAULT_PREFIX}${string}` | `${typeof CALENDAR_HIDDEN_PREFIX}${string}`

export function calendarDefaultKey(accountId: string): `${typeof CALENDAR_DEFAULT_PREFIX}${string}` {
  return `${CALENDAR_DEFAULT_PREFIX}${accountId}`
}

export function calendarHiddenKey(accountId: string): `${typeof CALENDAR_HIDDEN_PREFIX}${string}` {
  return `${CALENDAR_HIDDEN_PREFIX}${accountId}`
}

/** The contract's rule for a calendar id kept in preferences: up to 200 characters. */
function isCalendarId(value: unknown): value is string {
  return typeof value === 'string' && [...value].length <= 200
}

/** The contract's rule: a calendar id. */
function isValidCalendarDefault(value: unknown): value is string {
  return isCalendarId(value)
}

/** The contract's rule: up to 100 calendar ids. */
function isValidCalendarHidden(value: unknown): value is string[] {
  return Array.isArray(value) && value.length <= 100 && value.every(isCalendarId)
}

/** Whether `value` is valid for a per-account calendar field. */
export function isValidCalendarAccountField(field: CalendarAccountField, value: unknown): boolean {
  return field.startsWith(CALENDAR_DEFAULT_PREFIX) ? isValidCalendarDefault(value) : isValidCalendarHidden(value)
}

/** The calendar id stored as `accountId`'s default, or `null`. Whether it still exists is the caller's to check. */
export function calendarDefaultOf(prefs: Preferences, accountId: string): string | null {
  const value = prefs[calendarDefaultKey(accountId)]
  return isValidCalendarDefault(value) ? value : null
}

/** The calendar ids `accountId` hides; none when nothing is stored. */
export function calendarHiddenOf(prefs: Preferences, accountId: string): readonly string[] {
  const value = prefs[calendarHiddenKey(accountId)]
  return isValidCalendarHidden(value) ? value : []
}

/** One field per account: the searches saved there, in the order shown. */
const SAVED_SEARCHES_PREFIX = 'savedSearches:'

/** A date preset kept as itself, so it moves with the days. */
export type DatePreset = 'today' | 'last7' | 'last30'

export interface SavedSearch {
  name: string
  q?: string
  scope: SearchScope
  /** With `folder` scope only. */
  folder?: string
  /** No `since` or `until` with `date`. */
  filters?: SearchFilters
  date?: DatePreset
}

export const MAX_SAVED_SEARCHES = 20
export const MAX_SAVED_SEARCH_NAME = 60
export const MAX_SAVED_SEARCH_WORDS = 200

export function savedSearchesKey(accountId: string): string {
  return `${SAVED_SEARCHES_PREFIX}${accountId}`
}

const DATE_PRESETS: readonly unknown[] = ['today', 'last7', 'last30']
const FILTER_KEYS = new Set(['unread', 'flagged', 'attachments', 'from', 'to', 'with', 'since', 'until', 'largerMb'])
const SAVED_SEARCH_KEYS = new Set(['name', 'q', 'scope', 'folder', 'filters', 'date'])

function hasControl(text: string): boolean {
  return [...text].some((char) => {
    const code = char.codePointAt(0) ?? 0
    return code < 0x20 || (code >= 0x7f && code < 0xa0)
  })
}

function isText(value: unknown, longest: number): value is string {
  return typeof value === 'string' && [...value].length <= longest && !hasControl(value)
}

function isDay(value: unknown): boolean {
  return typeof value === 'string' && /^\d{4}-\d{2}-\d{2}$/.test(value) && !Number.isNaN(Date.parse(`${value}T00:00:00Z`))
}

/** The contract's rule for a saved search's filters; `true` when one of them is on. */
function savedFiltersOn(filters: unknown): boolean | null {
  if (!isRecord(filters) || !Object.keys(filters).every((key) => FILTER_KEYS.has(key))) return null
  const { unread, flagged, attachments, from, to, since, until, largerMb } = filters
  const text = [from, to, filters.with]
  if (![unread, flagged, attachments].every((toggle) => toggle === undefined || typeof toggle === 'boolean')) return null
  if (!text.every((value) => value === undefined || isText(value, 200))) return null
  if (![since, until].every((day) => day === undefined || isDay(day))) return null
  if (typeof since === 'string' && typeof until === 'string' && since > until) return null
  if (largerMb !== undefined && !(typeof largerMb === 'number' && Number.isInteger(largerMb) && largerMb >= 1 && largerMb <= 1000)) return null
  return unread === true || flagged === true || attachments === true || text.some((value) => value) || !!since || !!until || largerMb !== undefined
}

/** The contract's rule for one saved search. */
function isValidSavedSearch(value: unknown): value is SavedSearch {
  if (!isRecord(value) || !Object.keys(value).every((key) => SAVED_SEARCH_KEYS.has(key))) return false
  const { name, q = '', scope, folder, filters, date } = value
  if (!isText(name, MAX_SAVED_SEARCH_NAME) || name.trim() === '' || !isText(q, MAX_SAVED_SEARCH_WORDS)) return false
  if (scope === 'folder' ? !(typeof folder === 'string' && folder !== '' && [...folder].length <= 1000) : scope !== 'all_folders' || folder !== undefined) {
    return false
  }
  if (date !== undefined && !DATE_PRESETS.includes(date)) return false
  const on = filters === undefined ? false : savedFiltersOn(filters)
  if (on === null) return false
  if (date !== undefined && isRecord(filters) && (filters.since !== undefined || filters.until !== undefined)) return false
  return q !== '' || date !== undefined || on
}

/** The contract's rule: up to 20 saved searches. */
export function isValidSavedSearches(value: unknown): value is SavedSearch[] {
  return Array.isArray(value) && value.length <= MAX_SAVED_SEARCHES && value.every(isValidSavedSearch)
}

/** The searches saved in `accountId`, none when nothing is stored. */
export function savedSearchesOf(prefs: Preferences, accountId: string): SavedSearch[] {
  const value = prefs[savedSearchesKey(accountId)]
  return isValidSavedSearches(value) ? value : []
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

/**
 * A language this build doesn't ship, kept so a newer build that does ship it still finds it, and so
 * saving another field doesn't erase it. `languageOf` treats it as absent.
 */
function isKeptAsSent(field: PreferenceField, value: unknown): boolean {
  return field === 'language' && typeof value === 'string'
}

/** Valid known fields kept, invalid known fields dropped, unknown fields carried
 * through. Anything but an object is `{}`. */
export function parsePreferences(doc: unknown): Preferences {
  const result: Preferences = {}
  if (!isRecord(doc)) return result
  for (const [key, value] of Object.entries(doc)) {
    if (isKnownField(key) && !isValidPreference(key, value) && !isKeptAsSent(key, value)) continue
    if (key.startsWith(FOLDER_ORDER_PREFIX) && !isValidFolderOrder(value)) continue
    if (isFolderIconsField(key) && !isValidFolderIcons(value)) continue
    if (key.startsWith(NOTIFY_FOLDERS_PREFIX) && !isValidNotifyFolders(value)) continue
    if (key.startsWith(CALENDAR_DEFAULT_PREFIX) && !isValidCalendarDefault(value)) continue
    if (key.startsWith(CALENDAR_HIDDEN_PREFIX) && !isValidCalendarHidden(value)) continue
    if (key.startsWith(SAVED_SEARCHES_PREFIX) && !isValidSavedSearches(value)) continue
    if (value === null || value === undefined) continue
    result[key] = value
  }
  return result
}

/** The contract's cap on the whole document, measured as compact JSON. */
const MAX_PREFERENCES_BYTES = 16384

/** `prefs`' size as the server measures it. */
function preferencesBytes(prefs: Preferences): number {
  return new TextEncoder().encode(JSON.stringify(prefs)).length
}

/** Whether `next` may replace `prefs`: within the server's cap, or no larger than before (a
 * removal always goes through). */
export function preferencesFit(prefs: Preferences, next: Preferences): boolean {
  const size = preferencesBytes(next)
  return size <= MAX_PREFERENCES_BYTES || size <= preferencesBytes(prefs)
}

/** `patch` applied to `prefs` (`null` removes), then parsed. */
export function applyPatch(prefs: Preferences, patch: PreferencesPatch): Preferences {
  const next: Record<string, unknown> = { ...prefs }
  for (const [key, value] of Object.entries(patch)) {
    if (value === null) delete next[key]
    else next[key] = value
  }
  return parsePreferences(next)
}

/** The field's value, or its default when absent. */
export function preferenceOf<K extends PreferenceField>(
  prefs: Preferences,
  field: K,
): NonNullable<KnownPreferences[K]> | (typeof DEFAULT_PREFERENCES)[K] {
  if (field === 'language' && languageOf(prefs) === null) return DEFAULT_PREFERENCES[field]
  return prefs[field] ?? DEFAULT_PREFERENCES[field]
}

/** The chosen language if this build ships it, else `null` (the brand and the browser decide). */
export function languageOf(prefs: Preferences): string | null {
  const value = prefs.language
  return typeof value === 'string' && isShipped(value) ? value : null
}

// --- This device's copy ----------------------------------------------------------

/** Keep in sync with the pre-paint script, `frontend/public/theme-init.js`. */
export const LOCAL_KEY = 'eigenpost-preferences'
/** Before preferences, the theme lived alone here. Read once into the copy, then removed. */
export const LEGACY_THEME_KEY = 'eigenpost-theme'
/** Fired in this tab after the copy is written (other tabs get `storage`). */
export const PREFERENCES_EVENT = 'eigenpost:preferences-change'

/** `prefs`: the last known server document; `pending`: changes not yet saved, merged
 * over `prefs` when read; `owner`: the user id who made them, `null` when made signed
 * out (the sign-in screen, the old theme key). */
export interface LocalCopy {
  prefs: Preferences
  pending: PreferencesPatch
  owner: string | null
}

/** Pending entries kept only when valid (`null` removes, so it is valid too). */
function parsePending(value: unknown): PreferencesPatch {
  const result: PreferencesPatch = {}
  if (!isRecord(value)) return result
  for (const [key, entry] of Object.entries(value)) {
    if (entry === null || !isKnownField(key) || isValidPreference(key, entry)) result[key] = entry
  }
  return result
}

/** What the copy says now: `pending` over `prefs`. */
export function mergedPreferences(copy: LocalCopy): Preferences {
  return applyPatch(copy.prefs, copy.pending)
}

function emptyCopy(): LocalCopy {
  return { prefs: {}, pending: {}, owner: null }
}

/** `copy` with `patch` added to `pending` by `owner`. Pending fields of a different
 * owner are dropped first: they are not this person's choices. */
export function withChange(copy: LocalCopy, patch: PreferencesPatch, owner: string | null): LocalCopy {
  const pending = copy.owner === owner ? copy.pending : {}
  return { ...copy, pending: { ...pending, ...patch }, owner }
}

/**
 * Reads the copy; empty when there is none, it is unreadable, or storage is blocked
 * (private modes, disabled site data). A theme under the old key that the copy lacks
 * becomes a pending change, and the old key is removed.
 */
export function readLocalCopy(): LocalCopy {
  if (typeof window === 'undefined') return emptyCopy()
  const stored = readStoredJson(inLocal, LOCAL_KEY)
  const legacy = readStored(inLocal, LEGACY_THEME_KEY)
  let copy = emptyCopy()
  if (isRecord(stored)) {
    copy = {
      prefs: parsePreferences(stored.prefs),
      pending: parsePending(stored.pending),
      owner: typeof stored.owner === 'string' ? stored.owner : null,
    }
  }
  if (legacy !== null) {
    if (
      isValidPreference('theme', legacy) &&
      copy.owner === null &&
      !('theme' in copy.prefs) &&
      !('theme' in copy.pending)
    ) {
      copy = withChange(copy, { theme: legacy }, null)
    }
    if (writeLocalCopy(copy, false)) writeStored(inLocal, LEGACY_THEME_KEY, null)
  }
  return copy
}

/** Writes the copy; false when storage is blocked. `notify` fires `PREFERENCES_EVENT`. */
export function writeLocalCopy(copy: LocalCopy, notify = true): boolean {
  if (!writeStored(inLocal, LOCAL_KEY, JSON.stringify(copy))) return false
  if (notify) window.dispatchEvent(new Event(PREFERENCES_EVENT))
  return true
}

// --- Theme on <html> ---------------------------------------------------------------

export function systemPrefersDark(): boolean {
  return typeof window !== 'undefined' && window.matchMedia('(prefers-color-scheme: dark)').matches
}

function resolveTheme(theme: Theme): 'light' | 'dark' {
  return theme === 'system' ? (systemPrefersDark() ? 'dark' : 'light') : theme
}

export function applyTheme(theme: Theme): void {
  document.documentElement.classList.toggle('dark', resolveTheme(theme) === 'dark')
}

/** Keeps a `system` theme following the OS while mounted; returns the cleanup. */
export function followSystemTheme(): () => void {
  const mql = window.matchMedia('(prefers-color-scheme: dark)')
  const handleChange = () => applyTheme('system')
  mql.addEventListener('change', handleChange)
  return () => mql.removeEventListener('change', handleChange)
}

// --- Density on <html> -------------------------------------------------------------

/** Sets `data-density` on `<html>`; the `compact:` variant in the shared theme (`@eigenpost/ui` styles.css) reads it. */
export function applyDensity(density: Density): void {
  document.documentElement.dataset.density = density
}

// --- Text size, contrast and motion on <html> ---------------------

/** Sets `data-text-size` on `<html>`; the shared theme scales the root font size from it. */
export function applyTextSize(textSize: TextSize): void {
  document.documentElement.dataset.textSize = textSize
}

/** Sets `data-contrast` on `<html>`; the shared theme raises the muted and border tokens for `high`. */
export function applyContrast(contrast: Contrast): void {
  document.documentElement.dataset.contrast = contrast
}

/** Sets `data-motion` on `<html>`; `always` turns motion off as the system setting does. */
export function applyMotion(reduceMotion: ReduceMotion): void {
  document.documentElement.dataset.motion = reduceMotion
}
