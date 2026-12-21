/**
 * Dark mode for mail that brings its own colours, the way Gmail's and Outlook's apps do it: each
 * colour is mapped on its own instead of the whole mail keeping a white page. Light backgrounds go
 * dark (white becomes the app's background, light tints stay a shade apart), dark text goes light,
 * vivid colours keep their hue, and every text colour is checked against the background it ends up
 * on. Dark areas, images and anything over a background image are left as the sender made them.
 * Mail with a dark design of its own (`ownDark`) keeps it, except what the design forgot: senders
 * often turn the text light and leave a card white, or the page dark and leave a text black.
 *
 * It reads the colours the browser computed in the mail's frame, so a colour from a stylesheet, an
 * attribute (`bgcolor`, `<font color>`) or an inline style is handled the same way. All colours are
 * read before any is written: a parent's new colour would otherwise be read again as a child's.
 */
import type { MailRecolour } from '@/lib/sanitize-mail'

interface Rgb {
  r: number
  g: number
  b: number
  /** 0 to 1. */
  a: number
}

interface Lch {
  l: number
  c: number
  h: number
}

/** At or below this lightness a background already reads as dark, and stays. */
const DARK_ENOUGH = 0.4
/** Chroma above which a colour is the sender's brand or a button, not a page tint. */
const VIVID = 0.09
/** At or above this lightness a background is the page itself. */
const WHITE = 0.985
/** How much lighter than the page a panel a shade off white is drawn. */
const PANEL_STEP = 0.1
/** The lightness a light vivid background is brought down to: dark enough for white text to
 * reach the contrast on any hue (at 0.55 a yellow leaves neither white nor black enough). */
const VIVID_LIGHTNESS = 0.5
/** WCAG AA for body text. */
const MIN_CONTRAST = 4.5
/** Below this, light text on a light background is no design, not even a pale button. */
const LOST_CONTRAST = 2
/** What stands for an empty preview line: blanks and characters that draw nothing. */
const BLANK = /^[\s\p{Default_Ignorable_Code_Point}]*$/u

const clamp = (value: number, low: number, high: number) => Math.min(high, Math.max(low, value))

function toLinear(channel: number): number {
  const c = channel / 255
  return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4
}

function fromLinear(value: number): number {
  const c = value <= 0.0031308 ? value * 12.92 : 1.055 * value ** (1 / 2.4) - 0.055
  return c * 255
}

function rgbToLch({ r, g, b }: Rgb): Lch {
  const lr = toLinear(r)
  const lg = toLinear(g)
  const lb = toLinear(b)
  const l = Math.cbrt(0.4122214708 * lr + 0.5363325363 * lg + 0.0514459929 * lb)
  const m = Math.cbrt(0.2119034982 * lr + 0.6806995451 * lg + 0.1073969566 * lb)
  const s = Math.cbrt(0.0883024619 * lr + 0.2817188376 * lg + 0.6299787005 * lb)
  const L = 0.2104542553 * l + 0.793617785 * m - 0.0040720468 * s
  const A = 1.9779984951 * l - 2.428592205 * m + 0.4505937099 * s
  const B = 0.0259040371 * l + 0.7827717662 * m - 0.808675766 * s
  return { l: L, c: Math.hypot(A, B), h: Math.atan2(B, A) }
}

/** Linear sRGB channels, possibly out of gamut. */
function lchToLinear({ l, c, h }: Lch): [number, number, number] {
  const A = c * Math.cos(h)
  const B = c * Math.sin(h)
  const l_ = (l + 0.3963377774 * A + 0.2158037573 * B) ** 3
  const m_ = (l - 0.1055613458 * A - 0.0638541728 * B) ** 3
  const s_ = (l - 0.0894841775 * A - 1.291485548 * B) ** 3
  return [
    4.0767416621 * l_ - 3.3077115913 * m_ + 0.2309699292 * s_,
    -1.2684380046 * l_ + 2.6097574011 * m_ - 0.3413193965 * s_,
    -0.0041960863 * l_ - 0.7034186147 * m_ + 1.707614701 * s_,
  ]
}

/** Back to sRGB, giving up chroma (never lightness or hue) until it fits. */
function lchToRgb(lch: Lch, a: number): Rgb {
  const inGamut = (channels: number[]) => channels.every((v) => v >= -0.0001 && v <= 1.0001)
  let color = { ...lch, l: clamp(lch.l, 0, 1) }
  if (!inGamut(lchToLinear(color))) {
    let low = 0
    let high = color.c
    for (let i = 0; i < 20; i++) {
      const mid = (low + high) / 2
      if (inGamut(lchToLinear({ ...color, c: mid }))) low = mid
      else high = mid
    }
    color = { ...color, c: low }
  }
  const [r, g, b] = lchToLinear(color).map((v) => clamp(Math.round(fromLinear(clamp(v, 0, 1))), 0, 255))
  return { r, g, b, a }
}

function luminance({ r, g, b }: Rgb): number {
  return 0.2126 * toLinear(r) + 0.7152 * toLinear(g) + 0.0722 * toLinear(b)
}

function contrast(one: Rgb, two: Rgb): number {
  const a = luminance(one)
  const b = luminance(two)
  return (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05)
}

/** `rgb()`/`rgba()` as browsers compute colours, hex, and `oklch()` as the app's theme writes them. */
export function parseColour(value: string): Rgb | null {
  const text = value.trim().toLowerCase()
  const hex = /^#([0-9a-f]{3}|[0-9a-f]{6})$/.exec(text)
  if (hex) {
    const digits = hex[1].length === 3 ? hex[1].replace(/./g, '$&$&') : hex[1]
    const at = (i: number) => parseInt(digits.slice(i, i + 2), 16)
    return { r: at(0), g: at(2), b: at(4), a: 1 }
  }
  const rgb = /^rgba?\(([^)]*)\)$/.exec(text)
  if (rgb) {
    const parts = rgb[1].split(/[\s,/]+/).filter(Boolean)
    if (parts.length < 3) return null
    const channel = (part: string) => (part.endsWith('%') ? (Number.parseFloat(part) * 255) / 100 : Number(part))
    const alpha = parts[3] === undefined ? 1 : parts[3].endsWith('%') ? Number.parseFloat(parts[3]) / 100 : Number(parts[3])
    const values = [channel(parts[0]), channel(parts[1]), channel(parts[2]), alpha]
    if (values.some(Number.isNaN)) return null
    return { r: values[0], g: values[1], b: values[2], a: values[3] }
  }
  const oklch = /^oklch\(([^)]*)\)$/.exec(text)
  if (oklch) {
    const parts = oklch[1].split(/[\s/]+/).filter(Boolean)
    if (parts.length < 3) return null
    const l = parts[0].endsWith('%') ? Number.parseFloat(parts[0]) / 100 : Number(parts[0])
    const c = Number.parseFloat(parts[1])
    const h = parts[2] === 'none' ? 0 : (Number.parseFloat(parts[2]) * Math.PI) / 180
    const a = parts[3] === undefined ? 1 : parts[3].endsWith('%') ? Number.parseFloat(parts[3]) / 100 : Number(parts[3])
    if ([l, c, h, a].some(Number.isNaN)) return null
    return lchToRgb({ l, c, h }, a)
  }
  return null
}

/** The comma form, which every CSS parser reads (jsdom's ignores the space-separated one). */
function css({ r, g, b, a }: Rgb): string {
  return a >= 1 ? `rgb(${r}, ${g}, ${b})` : `rgba(${r}, ${g}, ${b}, ${Math.round(a * 1000) / 1000})`
}

/** A background on the dark page. White becomes the page, light tints keep their order and hue a
 * shade above it, vivid colours keep their hue at a lightness white text reads on. */
function darkBackground(colour: Rgb, page: Lch): Rgb {
  const lch = rgbToLch(colour)
  if (lch.l <= DARK_ENOUGH) return colour
  if (lch.c >= VIVID) return lchToRgb({ ...lch, l: Math.min(lch.l, VIVID_LIGHTNESS) }, colour.a)
  if (lch.l >= WHITE) return lchToRgb({ ...page, c: 0 }, colour.a)
  // A panel a shade off white (a card, a footer, a quoted block) is drawn to stand apart from the
  // page, as it did on white; darker greys stay in order up to where dark ones are kept.
  const lift = page.l + PANEL_STEP
  const l = lift + ((1 - lch.l) / (1 - DARK_ENOUGH)) * Math.max(DARK_ENOUGH - lift, 0)
  return lchToRgb({ ...lch, l }, colour.a)
}

/** Text on the background it now sits on: dark text made for a light page goes light, keeping
 * its hue, then is moved further until it reads. */
function darkText(colour: Rgb, wasOnLight: boolean, background: Rgb): Rgb {
  const lch = rgbToLch(colour)
  let l = wasOnLight && lch.l < 0.65 ? 0.93 - lch.l * 0.35 : lch.l
  // Towards whichever end can reach the contrast: on a mid colour only one of them can.
  const black: Rgb = { r: 0, g: 0, b: 0, a: 1 }
  const white: Rgb = { r: 255, g: 255, b: 255, a: 1 }
  const towardsLight = contrast(white, background) >= contrast(black, background)
  for (let i = 0; i < 50; i++) {
    const candidate = lchToRgb({ ...lch, l }, 1)
    if (contrast(candidate, background) >= MIN_CONTRAST) break
    if (towardsLight ? l >= 1 : l <= 0) break
    l = clamp(towardsLight ? l + 0.02 : l - 0.02, 0, 1)
  }
  return lchToRgb({ ...lch, l }, colour.a)
}

const SKIPPED = new Set(['IMG', 'PICTURE', 'VIDEO', 'SVG', 'CANVAS', 'SOURCE', 'BR', 'WBR', 'STYLE', 'HEAD', 'META', 'TITLE'])
/** Wins over `color` for the letters; some senders set both. */
const TEXT_FILL = '-webkit-text-fill-color'
const SIDES = ['top', 'right', 'bottom', 'left'] as const

interface Read {
  element: HTMLElement
  background: Rgb | null
  text: Rgb | null
  borders: (Rgb | null)[]
  /** The nearest solid background behind it, as the sender drew it. */
  behind: Rgb
  /** The element that draws `behind`, null for the bare page. */
  surface: Read | null
  /** The surface around that one, on the element that draws it. */
  outer: Read | null
  /** An image sits right on it, more than a tracking pixel. */
  holdsImage: boolean
  /** It has text of its own that shows, unlike a hidden preview line. */
  showsText: boolean
  hidden: boolean
  overImage: boolean
}

/** A background image or a gradient with colour in it: text over it is left as sent, since what
 * it sits on can't be known. The frame's own transparent gradient doesn't count. */
function drawsImage(value: string): boolean {
  if (value === '' || value === 'none') return false
  if (/url\(/i.test(value)) return true
  const colours = value.match(/rgba?\([^)]*\)|#[0-9a-f]{3,8}\b|oklch\([^)]*\)/gi) ?? []
  return colours.length === 0 ? !/transparent/i.test(value) : colours.some((colour) => (parseColour(colour)?.a ?? 1) > 0)
}

/** An image sized to count opens or to hold space, not to be seen. */
function isPixel(image: Element): boolean {
  return ['width', 'height'].some((side) => Number.parseFloat(image.getAttribute(side) ?? '') <= 2)
}

/** Whether an element hides what is in it, as mail hides its preview line. */
function hides(style: CSSStyleDeclaration): boolean {
  return (
    style.display === 'none' ||
    style.visibility === 'hidden' ||
    style.opacity === '0' ||
    Number.parseFloat(style.fontSize) <= 2 ||
    (style.overflow === 'hidden' && (style.maxHeight === '0px' || style.height === '0px'))
  )
}

/** The boxes a mail's dark design left light, with their new colour: those under text it turned
 * light, and those that only frame dark ones (the margins beside a dark middle). A light box with
 * text that reads, or an image made for it, is meant to be light. */
function forgottenSurfaces(reads: Read[], page: Lch): Map<Read, Rgb> {
  const isLight = (colour: Rgb | null): colour is Rgb => colour !== null && rgbToLch(colour).l > DARK_ENOUGH
  const lost = new Map<Read, Rgb>()
  const used = new Set<Read>()
  const frames = new Set<Read>()
  for (const { element, surface, outer, background, text, showsText, overImage, holdsImage } of reads) {
    if (surface === null) continue
    if (holdsImage || overImage) used.add(surface)
    // The box's own first sight of what it stands on: a dark box on a light one.
    if (surface.element === element && outer !== null && isLight(outer.background) && !isLight(background)) frames.add(outer)
    if (!isLight(surface.background) || text === null || !showsText || overImage) continue
    if (!isLight(text) || contrast(text, surface.background) >= LOST_CONTRAST) {
      used.add(surface)
      continue
    }
    // White would become the page itself: a card keeps standing apart from it.
    const card = rgbToLch(surface.background).l >= WHITE ? lchToRgb({ ...page, l: page.l + PANEL_STEP, c: 0 }, surface.background.a) : null
    lost.set(surface, card ?? darkBackground(surface.background, page))
  }
  for (const frame of frames) {
    if (!used.has(frame) && !lost.has(frame)) lost.set(frame, lchToRgb({ ...page, c: 0 }, 1))
  }
  return lost
}

/** The attribute that marks a document already recoloured, so a second pass leaves it alone. */
export const ADAPTED = 'data-eigenpost-dark'

/** Recolours the mail in `doc` for the dark theme. Safe to call twice. */
export function adaptMailColours(doc: Document, theme: MailRecolour): void {
  const root = doc.documentElement
  if (root.hasAttribute(ADAPTED) || doc.body === null) return
  const view = doc.defaultView
  if (view === null) return
  const pageColour = parseColour(theme.background) ?? { r: 10, g: 10, b: 10, a: 1 }
  const page = rgbToLch(pageColour)
  const white: Rgb = { r: 255, g: 255, b: 255, a: 1 }

  const reads = new Map<Element, Read>()
  const order: Read[] = []
  const visit = (element: Element, parent: Read | null) => {
    if (!(element instanceof view.HTMLElement) || SKIPPED.has(element.tagName.toUpperCase())) return
    const style = view.getComputedStyle(element)
    const background = parseColour(style.backgroundColor)
    const solid = background !== null && background.a >= 0.5 ? background : null
    const hidden = (parent?.hidden ?? false) || hides(style)
    const read: Read = {
      element,
      background: background !== null && background.a > 0 ? background : null,
      // What paints the letters, where the sender sets it apart from `color`.
      text: parseColour(style.getPropertyValue(TEXT_FILL)) ?? parseColour(style.color),
      borders: SIDES.map((side) => {
        const width = Number.parseFloat(style.getPropertyValue(`border-${side}-width`))
        const kind = style.getPropertyValue(`border-${side}-style`)
        if (!(width > 0) || kind === 'none' || kind === 'hidden') return null
        return parseColour(style.getPropertyValue(`border-${side}-color`))
      }),
      behind: solid ?? parent?.behind ?? white,
      surface: parent?.surface ?? null,
      outer: parent?.surface ?? null,
      holdsImage: !hidden && Array.from(element.children).some((child) => child.tagName === 'IMG' && !isPixel(child)),
      showsText: !hidden && Array.from(element.childNodes).some((node) => node.nodeType === 3 && !BLANK.test(node.nodeValue ?? '')),
      hidden,
      overImage: (parent?.overImage ?? false) || drawsImage(style.backgroundImage),
    }
    if (solid !== null) read.surface = read
    reads.set(element, read)
    order.push(read)
    for (const child of Array.from(element.children)) visit(child, read)
  }
  visit(root, null)

  const forgotten = theme.ownDark ? forgottenSurfaces(order, page) : new Map<Read, Rgb>()
  for (const read of order) {
    const { element } = read
    if (read.overImage) {
      // Set even though it stays as sent: the text fill of what is around the image is inherited, and wins
      // over the text's own colour.
      if (read.text !== null) {
        element.style.setProperty('color', css(read.text), 'important')
        element.style.setProperty(TEXT_FILL, css(read.text), 'important')
      }
      continue
    }
    const background = theme.ownDark ? forgotten.get(read) : read.background === null ? undefined : darkBackground(read.background, page)
    if (background !== undefined) element.style.setProperty('background-color', css(background), 'important')
    const drawn = theme.ownDark ? read.behind : darkBackground(read.behind, page)
    const behind = read.surface === null ? pageColour : (forgotten.get(read.surface) ?? drawn)
    if (read.text !== null && read.text.a > 0) {
      // In a dark design, near-black text that can't be read is text the design forgot.
      const wasOnLight = theme.ownDark
        ? rgbToLch(read.text).l <= DARK_ENOUGH && contrast(read.text, behind) < MIN_CONTRAST
        : rgbToLch(read.behind).l > DARK_ENOUGH
      const text = css(darkText(read.text, wasOnLight, behind))
      element.style.setProperty('color', text, 'important')
      element.style.setProperty(TEXT_FILL, text, 'important')
    }
    if (theme.ownDark) continue
    read.borders.forEach((colour, index) => {
      if (colour === null || colour.a === 0) return
      element.style.setProperty(`border-${SIDES[index]}-color`, css(darkBackground(colour, page)), 'important')
    })
  }
  // The page itself, where the mail leaves it bare; then the browser's own parts (scrollbars,
  // form controls) follow the dark page.
  if (reads.get(root)?.background === null) root.style.setProperty('background-color', css(pageColour), 'important')
  root.style.setProperty('color-scheme', 'dark', 'important')
  root.setAttribute(ADAPTED, '')
}
