import { keep, recall } from "./preference"
import { store } from "./store"

const key = "letterati.first-letter"

const blank = { name: "", text: "", sign: "", place: "", about: "" }
export type Draft = typeof blank

/** The first letter while it is written. It stays in this browser until
 * somebody has read it. */
const draft = store<Draft>(read(recall(key)))

export function read(kept: string | null): Draft {
  try {
    const found = JSON.parse(kept ?? "null") as Partial<Record<string, unknown>> | null
    if (!found) return blank
    return Object.fromEntries(
      Object.keys(blank).map((k) => [k, typeof found?.[k] === "string" ? found[k] : ""]),
    ) as Draft
  } catch {
    return blank
  }
}

export const useDraft = draft.use

export function pen(change: Partial<Draft>) {
  draft.set({ ...draft.get(), ...change })
  keep(key, JSON.stringify(draft.get()))
}

export function dropDraft() {
  draft.set(blank)
  keep(key, undefined)
}

/** Nothing was ever written here. Erasing it all is something else. */
export const isUntouched = (d: Draft) => d === blank

export const isBlank = (d: Draft) => Object.values(d).every((v) => !v.trim())
