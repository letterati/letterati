import { type Store, store } from "./store"

export type Preference<T extends string> = Store<T>

/** One choice kept in this browser. `read` turns what was kept, which may be
 * nothing or from another version, into a value that is valid now. */
export function preference<T extends string>(
  key: string,
  read: (kept: string | null) => T,
  apply: (value: T) => void,
): Preference<T> {
  const value = store(read(recall(key)))
  apply(value.get())
  return {
    ...value,
    set(next) {
      keep(key, next)
      apply(next)
      value.set(next)
    },
  }
}

export function recall(key: string) {
  try {
    return localStorage.getItem(key)
  } catch {
    return null
  }
}

/** Nothing forgets it. */
export function keep(key: string, value: string | undefined) {
  try {
    if (value === undefined) localStorage.removeItem(key)
    else localStorage.setItem(key, value)
  } catch {
    // Storage is off or full: it lasts as long as the page.
  }
}

/** Something written in this browser bit by bit, which all its tabs share: a
 * change starts from what was kept last, whichever tab kept it. */
export function shared<T>(key: string, read: (kept: string | null) => T) {
  let kept = recall(key)
  const { get, set, use } = store(read(kept))
  function refresh() {
    const now = recall(key)
    // Where storage is off, what this page has stays.
    if (now === kept) return
    kept = now
    set(read(now))
  }
  if (typeof window !== "undefined") window.addEventListener("storage", refresh)
  return {
    get,
    use,
    /** Giving back the same one changes nothing. */
    change(next: (now: T) => T) {
      refresh()
      const value = next(get())
      if (value === get()) return
      set(value)
      keep(key, JSON.stringify(value))
      kept = recall(key)
    },
  }
}

/** What is shown in this tab of the browser, for each of many: it is there again when the
 * page is loaded anew, and another tab has its own. */
export function visit<T>(key: string) {
  type All = Readonly<Record<string, T>>
  let was: All = {}
  try {
    was = (JSON.parse(sessionStorage.getItem(key) ?? "{}") ?? {}) as All
  } catch {
    // Storage is off, or what was kept is of no use.
  }
  const { get, set, use } = store(was)
  return {
    get,
    use,
    set(one: string, value: T) {
      set({ ...get(), [one]: value })
      try {
        sessionStorage.setItem(key, JSON.stringify(get()))
      } catch {
        // As above: it lasts as long as the page.
      }
    },
  }
}
