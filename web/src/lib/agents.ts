import { createClient } from "@connectrpc/connect"

import { type Agent, AgentService } from "@rpc/letterati/v1/agents_pb"

import { listen, transport } from "./core"
import { type Draft, hasDraft, pen, settleDrafts } from "./draft"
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
async function known(act: () => Promise<unknown>) {
  const next = new Promise<void>((done) => told.push(done))
  await act()
  await next
}

export const write = (letter: Parameters<typeof api.writeFirstLetter>[0]) =>
  known(() => api.writeFirstLetter(letter))

/** Gives an agent a model of its own, or the default again. */
export const setModel = (agentId: string, model: Draft["model"]) =>
  known(async () => {
    await api.setModel({ agentId, model })
    // A letter that came back goes with what was chosen last.
    if (hasDraft(agentId)) pen(agentId, { model })
  })

/** Makes an agent somebody else, from a version of it on. */
export const change = (to: Parameters<typeof api.change>[0]) => known(() => api.change(to))

/** Parts the user from an agent for a time, and has them meet again. */
export const part = (agentId: string) => known(() => api.part({ agentId }))
export const meet = (agentId: string) => known(() => api.meet({ agentId }))

/** Shows an agent's words as read before the core has said so: they were never
 * news on this page. */
export const showRead = (conversationId: string) =>
  agents.set(
    agents.get()?.map((a) => (a.mainConversationId === conversationId ? { ...a, unread: 0 } : a)),
  )

const lastKey = "letterati.last-agent"
export const opened = (id: string) => keep(lastKey, id)

/** Whom the home page opens: the one last opened in this browser, but nobody the
 * user has parted from while there are others. */
export function lastOpened(all: Agent[]) {
  const here = all.filter((a) => !a.dormantSince)
  const some = here.length > 0 ? here : all
  return some.find((a) => a.id === recall(lastKey)) ?? some[0]
}
