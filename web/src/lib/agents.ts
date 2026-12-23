import { createClient } from "@connectrpc/connect"

import { type Agent, AgentService } from "@rpc/letterati/v1/agents_pb"
import { ConversationService, type Event } from "@rpc/letterati/v1/conversations_pb"

import { transport } from "./core"
import { type Store, store } from "./store"
import { follow } from "./stream"

export const api = createClient(AgentService, transport)
const talk = createClient(ConversationService, transport)

/** Not known until the core has answered. */
const agents = store<Agent[] | undefined>(
  undefined,
  () =>
    follow({
      open: (signal) => api.watchAgents({}, { signal }),
      heard: ({ agents: next }) => {
        for (const agent of agents.get() ?? []) {
          const now = next.find((a) => a.id === agent.id)
          // A letter that came back was sent again, perhaps with other words.
          if (agent.problem && !agent.awake && !now?.problem)
            conversations.delete(agent.mainConversationId)
        }
        agents.set(next)
        told()
      },
    }).stop,
)

export const useAgents = agents.use

let told = () => {}

/** Writes the letter, and waits until the page knows what became of it. */
export async function write(letter: Parameters<typeof api.writeFirstLetter>[0]) {
  const next = new Promise<void>((done) => {
    told = done
  })
  await api.writeFirstLetter(letter)
  await next
}

const conversations = new Map<string, Store<Event[] | undefined>>()

const nowhere = store<Event[] | undefined>(undefined)

/** What happened in a conversation, in order; nothing until the core has
 * answered. */
export function useEvents(conversationId: string | undefined) {
  let events = conversationId === undefined ? nowhere : conversations.get(conversationId)
  if (conversationId !== undefined && !events) {
    events = watch(conversationId)
    conversations.set(conversationId, events)
  }
  return events!.use()
}

function watch(conversationId: string) {
  const events: Store<Event[] | undefined> = store<Event[] | undefined>(
    undefined,
    () =>
      follow({
        open: (signal) =>
          talk.watchConversation(
            { conversationId, after: events.get()?.at(-1)?.id ?? 0n },
            { signal },
          ),
        heard: ({ events: more }) => {
          const have = events.get()
          if (!have || more.length > 0) events.set([...(have ?? []), ...more])
        },
      }).stop,
  )
  return events
}
