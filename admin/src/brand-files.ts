/** The brand's files as the editor checks and shows them: their rules, the refusal of one that doesn't fit, what was picked. */
import { useEffect, useState } from 'react'
import type { Translate } from '@/i18n'

/** The widest a full logo is drawn, at any height. */
export const LOGO_MAX_WIDTH = 240

/** The width and height of an image, or null when it can't be read as one. */
export function imageSize(url: string): Promise<{ width: number; height: number } | null> {
  return new Promise((resolve) => {
    const image = new Image()
    image.onload = () => resolve({ width: image.naturalWidth, height: image.naturalHeight })
    image.onerror = () => resolve(null)
    image.src = url
  })
}

async function fileSize(file: File): Promise<{ width: number; height: number } | null> {
  const url = URL.createObjectURL(file)
  try {
    return await imageSize(url)
  } finally {
    URL.revokeObjectURL(url)
  }
}

/** What each kind of file takes, as the server checks it. */
export type BrandFileKind = 'logo' | 'mark' | 'icon' | 'favicon'

const KB = 1024

/** The rule each kind follows, in words; shown under its tiles in every state. */
export function fileRule(kind: BrandFileKind, t: Translate): string {
  if (kind === 'icon') return t('admin.brand.iconRule')
  if (kind === 'favicon') return t('admin.brand.faviconRule')
  return t('admin.brand.logoHint')
}

/** Why a picked file can't be taken, in words; null when it can. */
export async function fileProblem(kind: BrandFileKind, file: File, t: Translate): Promise<string | null> {
  const svg = file.type === 'image/svg+xml'
  const png = file.type === 'image/png'
  if (kind === 'logo' || kind === 'mark') {
    if (!svg && !png) return t('admin.brand.logoType')
    if (file.size > 256 * KB) return t('admin.brand.logoSize')
    return null
  }
  if (kind === 'icon') {
    if (!png || file.size > 512 * KB) return t('admin.brand.iconRule')
    const size = await fileSize(file)
    if (size === null || size.width !== size.height || size.width < 512) return t('admin.brand.iconRule')
    return null
  }
  if ((!svg && !png) || file.size > 100 * KB) return t('admin.brand.faviconRule')
  if (png) {
    const size = await fileSize(file)
    if (size === null || size.width !== size.height || size.width < 32) return t('admin.brand.faviconRule')
  }
  return null
}

export const ACCEPT: Record<BrandFileKind, string> = {
  logo: '.svg,.png,image/svg+xml,image/png',
  mark: '.svg,.png,image/svg+xml,image/png',
  icon: '.png,image/png',
  favicon: '.svg,.png,image/svg+xml,image/png',
}

/** A stored file, a file picked to replace it, or it dropped; and a refusal of what was picked. */
export interface FileChoice {
  file: File | null
  remove: boolean
  error: string | null
}

export const NO_CHOICE: FileChoice = { file: null, remove: false, error: null }

/** A picked file, drawn from memory until it is saved. */
export function useFileUrl(file: File | null): string | null {
  const [url, setUrl] = useState<string | null>(null)
  useEffect(() => {
    if (file === null) {
      setUrl(null)
      return
    }
    const next = URL.createObjectURL(file)
    setUrl(next)
    return () => URL.revokeObjectURL(next)
  }, [file])
  return url
}

/** The size of what a tile shows, for its notes: the picked file's, else the stored one's. */
export function useShownSize(url: string | null): { width: number; height: number } | null {
  const [size, setSize] = useState<{ url: string; size: { width: number; height: number } | null } | null>(null)
  useEffect(() => {
    if (url === null) return
    let cancelled = false
    void imageSize(url).then((next) => {
      if (!cancelled) setSize({ url, size: next })
    })
    return () => {
      cancelled = true
    }
  }, [url])
  return url !== null && size?.url === url ? size.size : null
}

