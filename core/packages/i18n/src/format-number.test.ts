import { afterEach, describe, expect, it } from 'vitest'
import { formatCount, formatSize } from './format-number'
import { setLanguage } from './index'

describe('formatSize', () => {
  afterEach(async () => {
    await setLanguage('en')
  })

  it('picks the unit and keeps one decimal under 10', () => {
    expect(formatSize(512)).toBe('512 byte')
    expect(formatSize(2_500)).toBe('2.5 kB')
    expect(formatSize(340_000)).toBe('340 kB')
    expect(formatSize(5_200_000)).toBe('5.2 MB')
  })

  it('prints in the language showing', async () => {
    await setLanguage('de')
    expect(formatSize(2_500)).toBe('2,5 kB')
    expect(formatCount(1234567)).toBe('1.234.567')
  })
})
