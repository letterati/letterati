import type { Agent } from "@rpc/letterati/v1/agents_pb"

import { keep, recall, shared } from "./preference"
import { store } from "./store"

/** What is being written and not sent yet: to the agents, by conversation, and
 * in the rooms, by names that begin with `rooms/`. Behind another `/` stands
 * what belongs to it. */
export type Words = Record<string, string>

const words = shared<Words>("letterati.unsent", readWords)

/** Where it was kept while there was one agent. */
const oldKey = "letterati.words"

export function readWords(kept: string | null): Words {
  try {
    const found = JSON.parse(kept ?? "{}") as unknown
    if (!found || typeof found !== "object") return {}
    return Object.fromEntries(Object.entries(found).filter(([, text]) => typeof text === "string"))
  } catch {
    return {}
  }
}

/** Forgets what was for agents that are gone, and what was to go along with it.
 * A room is never gone, only archived. What was written while there was one agent is for the oldest. */
export function settle(
  now: Words,
  agents: Pick<Agent, "mainConversationId">[],
  old?: string | null,
): Words {
  const to = agents.map((a) => a.mainConversationId)
  const kept = Object.entries(now).filter(
    ([id]) => id.startsWith("rooms/") || to.includes(id.split("/")[0]!),
  )
  if (old && to[0] && !now[to[0]]) kept.push([to[0], old])
  else if (kept.length === Object.keys(now).length) return now
  return Object.fromEntries(kept)
}

export function settleWords(agents: Agent[]) {
  words.change((now) => settle(now, agents, recall(oldKey)))
  if (agents.length > 0) keep(oldKey, undefined)
}

export const useWords = (draft: string) => words.use()[draft] ?? ""

export const setWords = (draft: string, to: string | ((now: string) => string)) =>
  words.change((now) => {
    const { ...next } = now
    const text = typeof to === "string" ? to : to(now[draft] ?? "")
    if (text) next[draft] = text
    else delete next[draft]
    return next
  })

/** Whom those words are for: those who were chosen, by their ids. */
export const useChosen = (draft: string) => useWords(`${draft}/to`).split(",").filter(Boolean)

/** Those whose words came back, since whoever they were for is not there. */
const back = store<ReadonlyMap<string, Back>>(new Map())

/** Why: they have left, or could not come in, or the directory they were to work in is
 * not there. */
export type Back = "left" | "joining" | "directory"

export const useCameBack = (draft: string) => back.use().get(draft)

export function setCameBack(draft: string, why: Back | undefined) {
  if (back.get().get(draft) === why) return
  const next = new Map(back.get())
  if (why) next.set(draft, why)
  else next.delete(draft)
  back.set(next)
}

export const setChosen = (draft: string, ids: string[]) => setWords(`${draft}/to`, ids.join(","))
