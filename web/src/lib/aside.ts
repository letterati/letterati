import type { Place } from "./marks"
import { within } from "./path"
import { shared, visit } from "./preference"
import type { StepAt } from "./steps"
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

/** What a conversation takes whose lines are as long as they get. */
const talking = 800

/** How wide the pane is where there is so much room for both. What is left over beside a
 * conversation is for the pane, where a list and what is chosen in it fit beside each other. */
export const fitting = (room: number, width?: number) =>
  Math.round(
    Math.max(
      narrowest,
      Math.min(
        room - besides,
        width ??
          Math.max(Math.min(620, Math.max(400, room * 0.44)), Math.min(1400, room - talking)),
      ),
    ),
  )

export type Tab = "steps" | "changes" | "files" | "terminal" | "details"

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
  /** The file that is looked at in place of the list: below the tree, or whole where the coding
   * agent edited one elsewhere. */
  file?: string
  /** The line of it that somebody came for, another each time they do. */
  line?: { at: number }
  /** What is to be looked at once it is known which trees there are. */
  sought?: Place
  /** The turn whose steps are looked at; the latest if none was chosen. */
  turn?: string
  /** The step that was chosen. Without one it is the one that the coding agent is at, and
   * goes on with it. */
  step?: Chosen
  /** Of the pictures that the step has, the one that is shown. */
  picture?: string
  /** Only what was edited in that turn is listed among the changes, and not all there are. */
  one: boolean
  /** Of the changes, the one that is seen beside the list, by what it is remembered by. */
  picked?: string
  /** Where there is no room for both, the step lies over the list. */
  front: boolean
}

/** A step, by its key before the core has given it an id. */
export interface Chosen {
  id: bigint
  key?: string
}

const fresh: View = {
  open: [],
  whole: [],
  directories: [],
  ignored: false,
  one: false,
  front: false,
}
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

/** Where a place is that the words of a message name: below the directory of the room, which is
 * the first of the trees, or in another one. */
export function found({ path, line, removed }: Place, trees: string[]): Partial<View> {
  const tree =
    trees.toSorted((a, b) => b.length - a.length).find((one) => within(one, path) !== path) ??
    trees[0]
  return {
    tree,
    file: tree === undefined ? path : within(tree, path),
    line: line && !removed ? { at: line } : undefined,
    sought: undefined,
  }
}

/** With it if it was not there, and without it if it was. */
export const toggled = (all: string[], one: string) =>
  all.includes(one) ? all.filter((o) => o !== one) : [...all, one]

/** The steps of a turn from the start, or what the coding agent is at where the turn is
 * the one that runs: `now` has that in front at once. */
export const ofTurn = (turn?: string, now = false): Partial<View> => ({
  turn,
  step: undefined,
  picture: undefined,
  front: now,
})

/** One step of a turn. */
export const atStep = ({ turnId, stepId }: StepAt): Partial<View> => ({
  ...ofTurn(turnId, true),
  step: { id: stepId },
})
