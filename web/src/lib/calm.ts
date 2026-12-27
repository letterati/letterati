import { useSyncExternalStore } from "react"

let asked: MediaQueryList | undefined
const query = () => (asked ??= matchMedia("(prefers-reduced-motion: reduce)"))
const watch = (changed: () => void) => {
  query().addEventListener("change", changed)
  return () => query().removeEventListener("change", changed)
}

/** Whether the user asked for nothing to move. */
export const useCalm = () =>
  useSyncExternalStore(
    watch,
    () => query().matches,
    () => true,
  )
