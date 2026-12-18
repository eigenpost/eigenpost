/**
 * `localStorage` and `sessionStorage` that never throw. Storage can refuse (private modes, blocked
 * site data, quota); that is logged and read as nothing saved.
 */

// Getters rather than the objects themselves: even touching `window.sessionStorage` can throw.
export const inLocal = () => window.localStorage
export const inSession = () => window.sessionStorage

/** The value under `key`, or `null` when none is saved or storage refuses. */
export function readStored(storage: () => Storage, key: string): string | null {
  try {
    return storage().getItem(key)
  } catch (err) {
    console.warn(`Could not read ${key}`, err)
    return null
  }
}

/** The JSON value under `key`, or `null` when none is saved, it is malformed, or storage refuses. */
export function readStoredJson(storage: () => Storage, key: string): unknown {
  const raw = readStored(storage, key)
  if (raw === null) return null
  try {
    return JSON.parse(raw)
  } catch (err) {
    console.warn(`Ignoring malformed ${key}`, err)
    return null
  }
}

/** Saves `value` under `key`, or removes the key for `null`; false when storage refuses. */
export function writeStored(storage: () => Storage, key: string, value: string | null): boolean {
  try {
    if (value === null) storage().removeItem(key)
    else storage().setItem(key, value)
    return true
  } catch (err) {
    console.warn(`Could not save ${key}`, err)
    return false
  }
}
