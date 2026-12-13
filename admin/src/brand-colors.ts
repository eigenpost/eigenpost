import type { CSSProperties } from 'react'

/** The brand accent: what counts as one, and the text colour that reads on it. */

export const HEX = /^#[0-9a-f]{6}$/i

/** Black or white text on `hex`, whichever reads better (WCAG relative luminance). */
export function textOn(hex: string): string {
  const channel = (offset: number) => {
    const value = parseInt(hex.slice(offset, offset + 2), 16) / 255
    return value <= 0.03928 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4
  }
  const luminance = 0.2126 * channel(1) + 0.7152 * channel(3) + 0.0722 * channel(5)
  return (luminance + 0.05) / 0.05 >= 1.05 / (luminance + 0.05) ? '#000000' : '#ffffff'
}

/** The accent as the theme's own variables; without a valid one the theme keeps its own, as the sign-in screen would. */
export function accentStyle(accent: string): CSSProperties {
  const value = accent.trim()
  return (HEX.test(value) ? { '--primary': value, '--primary-foreground': textOn(value), '--ring': value } : {}) as CSSProperties
}

function luminance(hex: string): number {
  const channel = (offset: number) => {
    const value = parseInt(hex.slice(offset, offset + 2), 16) / 255
    return value <= 0.03928 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4
  }
  return 0.2126 * channel(1) + 0.7152 * channel(3) + 0.0722 * channel(5)
}

/** The WCAG contrast ratio of two `#rrggbb` colours. */
export function contrast(a: string, b: string): number {
  const [high, low] = [luminance(a), luminance(b)].sort((x, y) => y - x) as [number, number]
  return (high + 0.05) / (low + 0.05)
}

/** Body text must read at this ratio on its page, as the server checks it. */
export const MIN_TEXT_CONTRAST = 4.5

/** An accent is used in a mode only when it stands out this much from the page, as the server decides. */
export const MIN_ACCENT_CONTRAST = 3

export type BrandMode = 'light' | 'dark'

export type SurfaceKey = 'background' | 'card' | 'sidebar' | 'muted' | 'highlight' | 'foreground' | 'mutedForeground' | 'sidebarForeground' | 'border' | 'input'

export type Palette = Record<SurfaceKey, string>

/** Each mode's default colours as the app's theme draws them, in hex, for the fields, the preview and the checks. */
export const DEFAULT_SURFACES: Record<BrandMode, Palette> = {
  light: {
    background: '#ffffff',
    card: '#ffffff',
    sidebar: '#fafafa',
    muted: '#f5f5f5',
    highlight: '#171717',
    foreground: '#0a0a0a',
    mutedForeground: '#636363',
    sidebarForeground: '#0a0a0a',
    border: '#e5e5e5',
    input: '#e5e5e5',
  },
  // The dark border and field outline are see-through white over the page; these are what shows.
  dark: {
    background: '#0a0a0a',
    card: '#171717',
    sidebar: '#171717',
    muted: '#262626',
    highlight: '#e5e5e5',
    foreground: '#fafafa',
    mutedForeground: '#a1a1a1',
    sidebarForeground: '#fafafa',
    border: '#232323',
    input: '#2f2f2f',
  },
}

/** A mode's colours: the brand's where set and valid, the default elsewhere. */
export function paletteFor(mode: BrandMode, surfaces: Partial<Record<SurfaceKey, string>>): Palette {
  const palette = { ...DEFAULT_SURFACES[mode] }
  for (const key of Object.keys(palette) as SurfaceKey[]) {
    const value = surfaces[key]?.trim()
    if (value !== undefined && HEX.test(value)) palette[key] = value.toLowerCase()
  }
  return palette
}

/**
 * Whether an accent is used on a page of this colour, as the server decides: `null` when there is no
 * valid accent to judge.
 */
export function accentReads(accent: string, page: string): boolean | null {
  const value = accent.trim()
  if (!HEX.test(value)) return null
  return contrast(value, page) >= MIN_ACCENT_CONTRAST
}

/** The theme's own corner radius, for a brand that doesn't set one. */
export const DEFAULT_RADIUS = '0.25rem'

function toHsl(hex: string): [number, number, number] {
  const [r, g, b] = [1, 3, 5].map((offset) => parseInt(hex.slice(offset, offset + 2), 16) / 255) as [number, number, number]
  const max = Math.max(r, g, b)
  const min = Math.min(r, g, b)
  const l = (max + min) / 2
  if (max === min) return [0, 0, l]
  const d = max - min
  const s = l > 0.5 ? d / (2 - max - min) : d / (max + min)
  const h = max === r ? (g - b) / d + (g < b ? 6 : 0) : max === g ? (b - r) / d + 2 : (r - g) / d + 4
  return [h * 60, s, l]
}

function toHex(h: number, s: number, l: number): string {
  const a = s * Math.min(l, 1 - l)
  const channel = (n: number) => {
    const k = (n + h / 30) % 12
    const value = l - a * Math.max(-1, Math.min(k - 3, 9 - k, 1))
    return Math.round(value * 255)
      .toString(16)
      .padStart(2, '0')
  }
  return `#${channel(0)}${channel(8)}${channel(4)}`
}

/** The accent's own hue and saturation at the nearest lightness that stands out from the page; `null` when none does. */
export function readableShade(accent: string, page: string): string | null {
  const [h, s, l] = toHsl(accent.trim().toLowerCase())
  // Away from the page: lighter on a dark page, darker on a light one.
  const step = luminance(page) < 0.18 ? 0.01 : -0.01
  for (let next = l + step; next >= 0 && next <= 1; next += step) {
    const shade = toHex(h, s, next)
    if (contrast(shade, page) >= MIN_ACCENT_CONTRAST) return shade
  }
  return null
}

/** The simple Background choices: the theme's own colours, warm paper tones, or soft tones of the accent's hue. */
export type BackgroundLook = 'neutral' | 'warm' | 'tinted'

/** The hue the warm tones take. */
const WARM_HUE = 42

/** The colours a look sets in a mode (all but the highlight, which stays the admin's); neutral sets none. */
export function lookColours(look: BackgroundLook, mode: BrandMode, accent: string): Partial<Palette> {
  if (look === 'neutral') return {}
  const value = accent.trim()
  const hue = look === 'warm' || !HEX.test(value) ? WARM_HUE : toHsl(value.toLowerCase())[0]
  const tone = (s: number, l: number) => toHex(hue, s, l)
  return mode === 'light'
    ? {
        background: tone(0.22, 0.955),
        card: tone(0.3, 0.98),
        sidebar: tone(0.2, 0.92),
        muted: tone(0.18, 0.9),
        border: tone(0.15, 0.84),
        input: tone(0.13, 0.8),
        foreground: tone(0.2, 0.12),
        mutedForeground: tone(0.08, 0.37),
        sidebarForeground: tone(0.15, 0.18),
      }
    : {
        background: tone(0.06, 0.08),
        card: tone(0.06, 0.11),
        sidebar: tone(0.06, 0.07),
        muted: tone(0.06, 0.15),
        border: tone(0.05, 0.17),
        input: tone(0.05, 0.21),
        foreground: tone(0.1, 0.91),
        mutedForeground: tone(0.05, 0.62),
        sidebarForeground: tone(0.07, 0.8),
      }
}

/** Which look a brand's colours are, or `null` when they are the admin's own. */
export function lookOf(light: Partial<Record<SurfaceKey, string>>, dark: Partial<Record<SurfaceKey, string>>, accent: string): BackgroundLook | null {
  const same = (typed: Partial<Record<SurfaceKey, string>>, want: Partial<Palette>) =>
    (Object.keys(DEFAULT_SURFACES.light) as SurfaceKey[]).every((key) => key === 'highlight' || (typed[key]?.trim().toLowerCase() ?? '') === (want[key] ?? ''))
  const looks: BackgroundLook[] = ['neutral', 'warm', 'tinted']
  return looks.find((look) => same(light, lookColours(look, 'light', accent)) && same(dark, lookColours(look, 'dark', accent))) ?? null
}
