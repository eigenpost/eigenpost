/**
 * Setup's phrases added to the shared ones (`@eigenpost/i18n`), and the shared translator re-exported,
 * so its pages import `t` and `useT` from here and every phrase is there before the first is asked for.
 */
import { addCatalogs } from '@eigenpost/i18n'

addCatalogs({
  english: import.meta.glob<unknown>('./locales/en/*.json', { eager: true, import: 'default' }),
  common: {},
  lazy: import.meta.glob<unknown>(['./locales/*/*.json', '!./locales/en/*.json'], { import: 'default' }),
})

export * from '@eigenpost/i18n'
