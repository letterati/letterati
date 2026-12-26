import { useState } from "react"

import { shared } from "./preference"

/** The groups the user has folded in this browser, each with what the page showed then.
 * One that opened by itself is no choice of theirs. */
type Folds = Record<string, string>

function readFolds(kept: string | null): Folds {
  try {
    const found = Object.entries(JSON.parse(kept ?? "{}") ?? {})
    return Object.fromEntries(found.filter((e): e is [string, string] => typeof e[1] === "string"))
  } catch {
    return {}
  }
}

const folds = shared("letterati.folds", readFolds)

/** Whether a group is open, and what opens and folds it. It is unless it was folded, and
 * opens again when the page comes to show something in it. */
export function useFold(key: string, holds: boolean, shown = "") {
  const [open, setOpen] = useState(() => {
    const at = folds.get()[key]
    return at === undefined || (holds && at !== shown)
  })
  const [seen, setSeen] = useState({ holds, shown })
  if (seen.holds !== holds || seen.shown !== shown) {
    setSeen({ holds, shown })
    if (holds) setOpen(true)
  }
  function fold(to: boolean) {
    setOpen(!to)
    folds.change((now) => {
      const others = Object.entries(now).filter(([one]) => one !== key)
      return Object.fromEntries(to ? [...others, [key, shown]] : others)
    })
  }
  return [open, fold] as const
}
