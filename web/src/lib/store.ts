import { useSyncExternalStore } from "react"

export interface Store<T> {
  get(): T
  set(value: T): void
  use(): T
}

/** One value many components read. `run` works while anybody does, and
 * returns what ends it. */
export function store<T>(value: T, run?: () => () => void): Store<T> {
  let now = value
  let end: (() => void) | undefined
  const listeners = new Set<() => void>()
  const get = () => now
  const subscribe = (listener: () => void) => {
    listeners.add(listener)
    if (listeners.size === 1) end = run?.()
    return () => {
      listeners.delete(listener)
      if (listeners.size === 0) end?.()
    }
  }
  return {
    get,
    set(next) {
      now = next
      for (const listener of listeners) listener()
    },
    use: () => useSyncExternalStore(subscribe, get, get),
  }
}
