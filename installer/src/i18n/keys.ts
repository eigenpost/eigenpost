/** Setup's own English file, added to the phrase keys `t` accepts. */
import type setup from './locales/en/setup.json'

type SetupEnglish = typeof setup

declare module '@eigenpost/i18n/keys' {
  interface AppPhrases extends SetupEnglish {}
}
