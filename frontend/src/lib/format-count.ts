import { t } from '@/i18n'

/** "1 message" / "1,234 messages". */
export function formatMessages(count: number): string {
  return t('common.messages', { count })
}
