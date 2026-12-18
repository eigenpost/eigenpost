/**
 * The app's colours for HTML mail that sets none of its own, in dark mode; `null` in light mode, where mail keeps its white page. The mail frame is
 * sandboxed and can't read the app's CSS variables, so their values are passed in.
 */
import { useMemo, useSyncExternalStore } from 'react'
import { usePreference } from '@/hooks/use-preference'
import { systemPrefersDark } from '@/lib/preferences'
import type { MailTheme } from '@/lib/sanitize-mail'

const DARK_QUERY = '(prefers-color-scheme: dark)'

function subscribeToSystemTheme(onChange: () => void): () => void {
  const mql = window.matchMedia(DARK_QUERY)
  mql.addEventListener('change', onChange)
  return () => mql.removeEventListener('change', onChange)
}

export function useMailTheme(): MailTheme | null {
  const theme = usePreference('theme')
  const systemDark = useSyncExternalStore(subscribeToSystemTheme, systemPrefersDark, () => false)
  const dark = theme === 'dark' || (theme === 'system' && systemDark)
  return useMemo(() => {
    if (!dark || typeof document === 'undefined') return null
    const style = getComputedStyle(document.documentElement)
    const background = style.getPropertyValue('--background').trim()
    const foreground = style.getPropertyValue('--foreground').trim()
    if (background === '' || foreground === '') return null
    return { background, foreground }
  }, [dark])
}
