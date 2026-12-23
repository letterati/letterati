import { createClient } from "@connectrpc/connect"

import { type Agent, AgentService } from "@rpc/letterati/v1/agents_pb"

import { listen, transport } from "./core"
import { store } from "./store"

export const api = createClient(AgentService, transport)

/** Not known until the core has answered. */
const agents = store<Agent[] | undefined>(undefined)
export const useAgents = agents.use

let told = () => {}
listen(({ agents: next }) => {
  agents.set(next)
  told()
})

/** Writes the letter, and waits until the page knows what became of it. */
export async function write(letter: Parameters<typeof api.writeFirstLetter>[0]) {
  const next = new Promise<void>((done) => {
    told = done
  })
  await api.writeFirstLetter(letter)
  await next
}
