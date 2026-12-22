import { useEffect, useRef, type RefObject } from 'react'

/** A value as it is now, for a timer that must not start over each time it changes. */
export function useLatest<T>(value: T): RefObject<T> {
  const ref = useRef(value)
  useEffect(() => {
    ref.current = value
  })
  return ref
}
