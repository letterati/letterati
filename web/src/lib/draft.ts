import type { Agent } from "@rpc/letterati/v1/agents_pb"

import { keep, recall, shared } from "./preference"
import { uuid } from "./uuid"

const blank = { name: "", text: "", sign: "", place: "", about: "" }

export type Draft = typeof blank & {
  /** A model for this agent alone. Without one it has the default. */
  model?: { provider: string; model: string }
  /** Where its machine is to come from. Without it there is to be none. */
  machine?: Source
  /** The Space it gets, when that is one over SSH. */
  space?: string
}

export const sources = ["kibotos", "ssh", "container"] as const
export type Source = (typeof sources)[number]

export interface Drafts {
  /** The id of the new letter, which its agent will have. There is always one,
   * so that the page to write it on has an address. */
  next: string
  /** What is written, of the new letter and of those that came back, by the
   * agent's id. */
  letters: Record<string, Draft>
}

/** First letters while they are written. They stay in this browser until
 * somebody has read them. */
const drafts = shared<Drafts>("letterati.letters", readDrafts)
drafts.change((now) => ({ ...now }))

/** Where the one letter was kept while there was one agent at most. */
const oldKey = "letterati.first-letter"

function parse(kept: string | null) {
  try {
    const found = JSON.parse(kept ?? "null") as unknown
    return typeof found === "object" ? (found as Record<string, unknown> | null) : null
  } catch {
    return null
  }
}

function toDraft(found: Record<string, unknown>): Draft {
  const words = Object.fromEntries(
    Object.keys(blank).map((k) => [k, typeof found[k] === "string" ? found[k] : ""]),
  ) as typeof blank
  const draft: Draft = { ...words }
  const { provider, model } = (found.model ?? {}) as Record<string, unknown>
  if (typeof provider === "string" && typeof model === "string") draft.model = { provider, model }
  const machine = sources.find((s) => s === found.machine)
  if (machine) draft.machine = machine
  if (typeof found.space === "string") draft.space = found.space
  return draft
}

export function readDrafts(kept: string | null): Drafts {
  const found = parse(kept)
  const letters = Object.entries((found?.letters ?? {}) as Record<string, unknown>)
  return {
    next: typeof found?.next === "string" ? found.next : uuid(),
    letters: Object.fromEntries(
      letters.flatMap(([id, d]) => (d && typeof d === "object" ? [[id, toDraft({ ...d })]] : [])),
    ),
  }
}

/** The one letter, from when it had no id. */
export function readOld(kept: string | null): Draft | undefined {
  const found = parse(kept)
  return found ? toDraft(found) : undefined
}

/** What is left to write, now that these are the agents. A letter somebody has
 * read is done with. The words of one that was taken back are for the next, if
 * that has none yet. */
export function settle(
  now: Drafts,
  agents: Pick<Agent, "id" | "name" | "awake">[],
  old?: Draft,
): Drafts {
  const letters = { ...now.letters }
  const [first] = agents
  if (old) {
    // It was the first agent's, unless that one was woken from elsewhere.
    const sent = first && (!first.awake || first.name === old.name.trim())
    letters[sent ? first.id : now.next] ??= old
  }
  const next = agents.some((a) => a.id === now.next) ? uuid() : now.next
  for (const [id, draft] of Object.entries(letters)) {
    const agent = agents.find((a) => a.id === id)
    if (id === next || agent?.awake === false) continue
    delete letters[id]
    if (!agent && isBlank(letters[next])) letters[next] = draft
  }
  const same =
    !old &&
    next === now.next &&
    Object.keys(letters).length === Object.keys(now.letters).length &&
    Object.entries(letters).every(([id, d]) => now.letters[id] === d)
  return same ? now : { next, letters }
}

export function settleDrafts(agents: Agent[]) {
  const old = readOld(recall(oldKey))
  drafts.change((now) => settle(now, agents, old))
  keep(oldKey, undefined)
}

/** The id of the new letter. */
export const useNext = () => drafts.use().next

/** Nothing when not a word of it was ever written here. Erasing it all is
 * something else. */
export const useDraft = (id: string): Draft | undefined => drafts.use().letters[id]

export const pen = (id: string, change: Partial<Draft>) =>
  drafts.change((now) => ({
    ...now,
    letters: { ...now.letters, [id]: { ...blank, ...now.letters[id], ...change } },
  }))

export const isBlank = (d: Draft = blank) =>
  [d.name, d.text, d.sign, d.place, d.about].every((v) => !v.trim())
