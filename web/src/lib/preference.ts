import { useSyncExternalStore } from "react"

export interface Preference<T extends string> {
  get(): T
  set(value: T): void
  use(): T
}

/** One choice kept in this browser. `read` turns what was kept, which may be
 * nothing or from another version, into a value that is valid now. */
export function preference<T extends string>(
  key: string,
  read: (kept: string | null) => T,
  apply: (value: T) => void,
): Preference<T> {
  let value = read(recall(key))
  const listeners = new Set<() => void>()
  apply(value)
  const get = () => value
  return {
    get,
    set(next) {
      value = next
      try {
        localStorage.setItem(key, next)
      } catch {
        // Storage is off or full: the choice lasts as long as the page.
      }
      apply(next)
      for (const listener of listeners) listener()
    },
    use: () =>
      useSyncExternalStore((listener) => {
        listeners.add(listener)
        return () => listeners.delete(listener)
      }, get),
  }
}

function recall(key: string) {
  try {
    return localStorage.getItem(key)
  } catch {
    return null
  }
}
