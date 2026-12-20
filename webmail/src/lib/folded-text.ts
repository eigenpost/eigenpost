import { lowerText } from '@eigenpost/i18n/locale-text'

/** Lowercased, accents dropped, so "theme" finds "Thème" too. */
export function foldedText(text: string): string {
  return lowerText(text).normalize('NFD').replace(/\p{M}/gu, '')
}
