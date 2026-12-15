/**
 * What the last session check said, kept so the app can open signed in when Eigenpost
 * doesn't answer at all and paint mail from the local cache. It holds only ids and
 * flags; the addresses live in the cache. It lives in localStorage rather than the cache
 * because the cache database is named by the user id, which has to be known first.
 *
 * Kept only while this device keeps mail. Storage that fails counts as no record.
 */
import { keepsMail } from '@/lib/mail-cache/db'
import { inLocal, readStoredJson, writeStored } from '@/lib/stored'

const OFFLINE_SESSION_KEY = 'eigenpost-offline-session'
/** Writing on every answer would be wasted work: a minute's precision is plenty. */
const ANSWER_INTERVAL_MS = 60_000

export interface OfflineSession {
  userId: string
  isAdministrator: boolean
  twoFactorEnabled: boolean
  /** ISO time of the last answer from Eigenpost. */
  lastAnswerAt: string
}

let lastNoted = 0

function parse(value: unknown): OfflineSession | null {
  if (typeof value !== 'object' || value === null) return null
  const record = value as Record<string, unknown>
  if (
    typeof record.userId !== 'string' ||
    record.userId === '' ||
    typeof record.isAdministrator !== 'boolean' ||
    typeof record.twoFactorEnabled !== 'boolean' ||
    typeof record.lastAnswerAt !== 'string'
  ) {
    return null
  }
  return {
    userId: record.userId,
    isAdministrator: record.isAdministrator,
    twoFactorEnabled: record.twoFactorEnabled,
    lastAnswerAt: record.lastAnswerAt,
  }
}

function store(record: OfflineSession) {
  writeStored(inLocal, OFFLINE_SESSION_KEY, JSON.stringify(record))
}

/** Records a successful session check. */
export function writeOfflineSession(session: Omit<OfflineSession, 'lastAnswerAt'>): void {
  if (!keepsMail()) return
  const now = Date.now()
  lastNoted = now
  store({
    userId: session.userId,
    isAdministrator: session.isAdministrator,
    twoFactorEnabled: session.twoFactorEnabled,
    lastAnswerAt: new Date(now).toISOString(),
  })
}

/** The record, or `null` when there is none, it is malformed, or storage fails. */
export function readOfflineSession(): OfflineSession | null {
  return parse(readStoredJson(inLocal, OFFLINE_SESSION_KEY))
}

export function clearOfflineSession(): void {
  lastNoted = 0
  writeStored(inLocal, OFFLINE_SESSION_KEY, null)
}

/** Eigenpost answered a request: moves the record's last-answer time on. */
export function noteAnswer(): void {
  const now = Date.now()
  if (now - lastNoted < ANSWER_INTERVAL_MS) return
  lastNoted = now
  if (!keepsMail()) return
  const record = readOfflineSession()
  if (record === null) return
  store({ ...record, lastAnswerAt: new Date(now).toISOString() })
}
