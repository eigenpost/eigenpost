/** A brand's pages, each one part of the brand editor, and their addresses. */

/** The brand's pages, under `/brands/:id/`; its Overview without one. A new brand shows every part on one page. */
export const BRAND_PAGES = ['', 'logo', 'colours', 'emails', 'used-by', 'language'] as const
export type BrandPage = (typeof BRAND_PAGES)[number]

/** The page a refused field is on. */
export function pageOf(field: string): BrandPage {
  if (field === 'name' || field === 'form') return ''
  if (field === 'language') return 'language'
  if (['hosts', 'domains', 'users', 'assignments'].includes(field)) return 'used-by'
  if (field === 'accent' || field === 'accentDark' || (field.startsWith('surfaces') && !field.endsWith('.logoBackground'))) return 'colours'
  return 'logo'
}

export function brandPath(id: string, page: BrandPage = ''): string {
  if (page !== '') return `/brands/${encodeURIComponent(id)}/${page}`
  return `/brands/${encodeURIComponent(id)}`
}

