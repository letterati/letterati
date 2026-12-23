import type { Agent } from "@rpc/letterati/v1/agents_pb"

import { keep, recall, shared } from "./preference"

/** What is being written to the agents and not sent yet, by conversation. */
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

/** Forgets what was for agents that are gone. What was written while there was
 * one agent is for the oldest. */
export function settle(
  now: Words,
  agents: Pick<Agent, "mainConversationId">[],
  old?: string | null,
): Words {
  const to = agents.map((a) => a.mainConversationId)
  const kept = Object.entries(now).filter(([id]) => to.includes(id))
  if (old && to[0] && !now[to[0]]) kept.push([to[0], old])
  else if (kept.length === Object.keys(now).length) return now
  return Object.fromEntries(kept)
}

export function settleWords(agents: Agent[]) {
  words.change((now) => settle(now, agents, recall(oldKey)))
  if (agents.length > 0) keep(oldKey, undefined)
}

export const useWords = (conversationId: string) => words.use()[conversationId] ?? ""

export const setWords = (conversationId: string, text: string) =>
  words.change((now) => {
    const { ...next } = now
    if (text) next[conversationId] = text
    else delete next[conversationId]
    return next
  })
