import { afterEach, describe, expect, it } from 'vitest'
import { setLanguage } from '@/i18n'
import { findFolderIcons, suggestFolderIcons } from './folder-icons'

afterEach(() => setLanguage('en'))

describe('folder icons', () => {
  it('are found by their other words, the closest first', () => {
    expect(findFolderIcons('invoice')).toEqual(['receipt'])
    expect(findFolderIcons('car')[0]).toBe('car')
    expect(findFolderIcons('credit card')).toEqual(['card'])
    expect(findFolderIcons('  ').length).toBeGreaterThan(100)
    expect(findFolderIcons('zzz')).toEqual([])
  })

  it('are suggested from the words of the folder name', () => {
    expect(suggestFolderIcons('Tax 2026')).toEqual(['bank', 'calculator'])
    expect(suggestFolderIcons('Invoices')).toEqual(['receipt'])
    // A word inside another is no match.
    expect(suggestFolderIcons('Carol')).toEqual([])
  })

  it("work in the person's language, and in English still", async () => {
    await setLanguage('de')
    expect(suggestFolderIcons('Rechnungen')).toContain('receipt')
    expect(suggestFolderIcons('Invoices')).toContain('receipt')
    await setLanguage('ja')
    expect(suggestFolderIcons('請求書2026')).toContain('receipt')
  })
})
