/** Names browsers hold: changing one loses what was saved under it. */
import { describe, expect, it } from 'vitest'
import { LANGUAGE_KEY, THEME_KEY } from '@/device-prefs'
import { REMEMBERED_KEY } from '@/sections/import-section'

describe('stored names', () => {
  it('keeps browser storage keys', () => {
    expect(THEME_KEY).toBe('eigenpost-theme')
    expect(LANGUAGE_KEY).toBe('eigenpost-admin-language')
    expect(REMEMBERED_KEY).toBe('eigenpost-admin-import:')
  })
})
