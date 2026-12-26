import type { StepPlace } from "./workplace"
import { shared, visit } from "./preference"
import { store } from "./store"

/** Whether the pane beside a room stands open on this device, and how wide. */
export interface Kept {
  open: boolean
  /** In pixels; none until somebody has changed it. */
  width?: number
}

export function readKept(kept: string | null): Kept {
  try {
    const { open, width } = (JSON.parse(kept ?? "{}") ?? {}) as Partial<Kept>
    return {
      open: open === true,
      width: typeof width === "number" && Number.isFinite(width) ? width : undefined,
    }
  } catch {
    return { open: false }
  }
}

export const kept = shared("letterati.aside", readKept)

/** The least that the pane needs, and what is left for the conversation. */
export const narrowest = 340
export const besides = 420

/** How wide the pane is where there is so much room for both. */
export const fitting = (room: number, width?: number) =>
  Math.round(
    Math.max(
      narrowest,
      Math.min(room - besides, width ?? Math.min(620, Math.max(400, room * 0.44))),
    ),
  )

export type Tab = "changes" | "files" | "terminal" | "details"

/** What is open in the pane of a room, for as long as the page is there. */
export interface View {
  /** Until one is chosen, the first there is something in. */
  tab?: Tab
  /** The path of the worktree that was chosen. */
  tree?: string
  /** The changes that are unfolded, and which of them as a whole. */
  open: string[]
  whole: string[]
  /** The directories that are unfolded, and whether what git ignores is there. */
  directories: string[]
  ignored: boolean
  /** The file that is looked at in place of the list. */
  file?: string
}

const fresh: View = { open: [], whole: [], directories: [], ignored: false }
const views = store<Readonly<Record<string, View>>>({})
/** The tabs alone outlast the page: whoever loads it anew at a terminal is at it again. */
const tabs = visit<Tab>("letterati.aside.tab")

export const useView = (room: string): View => {
  const tab = tabs.use()[room]
  return { ...(views.use()[room] ?? fresh), tab }
}

export function look(room: string, to: Partial<View> | ((now: View) => Partial<View>)) {
  const now = views.get()[room] ?? fresh
  const next = { ...now, ...(typeof to === "function" ? to(now) : to) }
  views.set({ ...views.get(), [room]: next })
  if (next.tab && next.tab !== tabs.get()[room]) tabs.set(room, next.tab)
}

/** With it if it was not there, and without it if it was. */
export const toggled = (all: string[], one: string) =>
  all.includes(one) ? all.filter((o) => o !== one) : [...all, one]

/** The step that is to be shown in the conversation of a room. */
export const wanted = store<({ room: string } & Pick<StepPlace, "turnId" | "stepId">) | undefined>(
  undefined,
)
