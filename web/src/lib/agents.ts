import { createClient } from "@connectrpc/connect"

import { type Agent, AgentService } from "@rpc/letterati/v1/agents_pb"

import { listen, transport } from "./core"
import { settleDrafts } from "./draft"
import { arrangeModels, setModels, type Target, type Use } from "./models"
import { keep, recall } from "./preference"
import { store } from "./store"
import { settleWords } from "./words"

export const api = createClient(AgentService, transport)

/** Not known until the core has answered. */
const agents = store<Agent[] | undefined>(undefined)
export const useAgents = agents.use

/** What an agent is called, for what is drawn too often to hear of all that
 * changes about it. */
export const nameOf = (id: string) => agents.get()?.find((a) => a.id === id)?.name

const told: (() => void)[] = []
listen(({ agents: next }) => {
  agents.set(next)
  settleDrafts(next)
  settleWords(next)
  for (const done of told.splice(0)) done()
})

/** Does something about an agent, and waits until the page knows what became
 * of it. */
export async function known(act: () => Promise<unknown>) {
  const next = new Promise<void>((done) => told.push(done))
  await act()
  await next
}

export const write = (letter: Parameters<typeof api.writeFirstLetter>[0]) =>
  known(() => api.writeFirstLetter(letter))

/** Gives an agent models of its own for a use, or without a list the default ones. */
export const setOwnModels = (agentId: string, use: Use, list?: Target[]) =>
  known(() => setModels(use, list, agentId))

/** Puts the models that an agent talks with in order for it, or without a list as they are in
 * its list. */
export const arrange = (agentId: string, list?: Target[]) =>
  known(() => arrangeModels(agentId, list))

/** Makes an agent somebody else, from a version of it on, or gives it a handle. */
export const change = (to: Parameters<typeof api.change>[0]) => known(() => api.change(to))

/** Makes an agent again what it was in an earlier version, from the one it has now. */
export const restoreVersion = (agentId: string, version: number, currentVersion: number) =>
  known(() => api.restoreVersion({ agentId, version, currentVersion }))

/** Gives an agent another colour, or none. */
export const setHue = (agentId: string, hue?: number) => known(() => api.setHue({ agentId, hue }))

/** Sets the language of an agent's instructions. */
export const setLanguage = (agentId: string, language: string) =>
  known(() => api.setLanguage({ agentId, language }))

/** Lets an agent see the rooms that the user has with a coding agent alone, and join
 * them, or no longer. */
export const setSeesAgentlessRooms = (agentId: string, sees: boolean) =>
  known(() => api.setSeesAgentlessRooms({ agentId, sees }))

/** Pauses an agent, and has it go on. */
export const pause = (agentId: string) => known(() => api.pause({ agentId }))
export const resume = (agentId: string) => known(() => api.resume({ agentId }))

/** Says goodbye to an agent, with some words or none, and meets it again. */
export const sayGoodbye = (to: Parameters<typeof api.sayGoodbye>[0]) =>
  known(() => api.sayGoodbye(to))
export const meet = (agentId: string) => known(() => api.meet({ agentId }))

/** How it stands between the user and an agent. One that is leaving still says
 * goodbye. */
export type Standing = "here" | "paused" | "leaving" | "parted"

export function standingOf({ dormantSince, goodbyeAt }: Agent): Standing {
  if (goodbyeAt) return dormantSince ? "parted" : "leaving"
  return dormantSince ? "paused" : "here"
}

export const isParted = (agent: Agent) => standingOf(agent) === "parted"

/** Whether an agent is shown where the user talks with them. One they have parted
 * from is gone from there once its last words are read: the way back to it is on
 * the admin side, and its addresses go on leading to it. */
export const isShown = (agent: Agent) => !isParted(agent) || agent.unread > 0

/** Whether something new can be begun with an agent. */
export const isHere = (agent: Agent) => agent.awake && standingOf(agent) === "here"

const lastKey = "letterati.last-agent"
export const opened = (id: string) => keep(lastKey, id)

/** Whom the home page opens: the one last opened in this browser, but nobody who
 * is paused or gone while there are others. Nobody when none is shown. */
export function lastOpened(all: Agent[]) {
  const here = all.filter((a) => !a.dormantSince)
  const some = here.length > 0 ? here : all.filter(isShown)
  return some.find((a) => a.id === recall(lastKey)) ?? some[0]
}
