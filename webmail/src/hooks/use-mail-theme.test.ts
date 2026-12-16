import { act, renderHook } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { useMailTheme } from '@/hooks/use-mail-theme'

describe('useMailTheme', () => {
  afterEach(() => {
    vi.restoreAllMocks()
    document.documentElement.removeAttribute('style')
  })

  it('follows an OS switch to dark while the theme is system', () => {
    const mql = new EventTarget() as EventTarget & { matches: boolean }
    mql.matches = false
    vi.spyOn(window, 'matchMedia').mockReturnValue(mql as unknown as MediaQueryList)
    document.documentElement.style.setProperty('--background', 'black')
    document.documentElement.style.setProperty('--foreground', 'white')

    const { result } = renderHook(() => useMailTheme())
    expect(result.current).toBeNull()

    act(() => {
      mql.matches = true
      mql.dispatchEvent(new Event('change'))
    })
    expect(result.current).toEqual({ background: 'black', foreground: 'white' })
  })
})
