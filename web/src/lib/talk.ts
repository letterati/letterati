import { createClient } from "@connectrpc/connect"

import { ConversationService, type Event } from "@rpc/letterati/v1/conversations_pb"

import { useAgents } from "./agents"
import { listen, transport } from "./core"
import { readOutbox, type Sent } from "./lines"
import { keep, preference, recall } from "./preference"
import { type Store, store } from "./store"

const talk = createClient(ConversationService, transport)
export const zone = Intl.DateTimeFormat().resolvedOptions().timeZone

export interface Talk {
  events: Event[]
  /** There are others before the first of them. */
  more: boolean
}

const talks = new Map<string, Store<Talk | undefined>>()
const nowhere = store<Talk | undefined>(undefined)

/** What happened in a conversation, in order: the latest of it, and all that
 * comes. Nothing until the core has answered. */
export function useTalk(conversationId: string | undefined) {
  let now = conversationId === undefined ? nowhere : talks.get(conversationId)
  if (conversationId !== undefined && !now) {
    now = watch(conversationId)
    talks.set(conversationId, now)
  }
  return now!.use()
}

function watch(conversationId: string) {
  const now: Store<Talk | undefined> = store<Talk | undefined>(undefined, () => {
    if (!now.get()) void load(conversationId)
    return () => {}
  })
  return now
}

/** What happened while the latest of a conversation was on its way. */
const loading = new Map<string, Event[]>()

async function load(conversationId: string) {
  if (loading.has(conversationId)) return
  const meanwhile: Event[] = []
  loading.set(conversationId, meanwhile)
  try {
    const { events, more } = await talk.listEvents({ conversationId })
    const last = events.at(-1)?.id ?? 0n
    talks.get(conversationId)?.set({
      events: [...events, ...meanwhile.filter((e) => e.id > last)],
      more,
    })
    arrived(events)
  } catch {
    // The core's next word is the time for another try.
  } finally {
    loading.delete(conversationId)
  }
}

listen(({ events, agents }) => {
  for (const [id, now] of talks) {
    const more = events.filter((e) => e.conversationId === id)
    const have = now.get()
    if (have) {
      if (more.length > 0) now.set({ ...have, events: [...have.events, ...more] })
    } else if (loading.has(id)) loading.get(id)!.push(...more)
    else void load(id)
  }
  arrived(events)
  // A letter that came back may be sent again with other words.
  for (const agent of agents)
    if (agent.problem && !agent.awake) returned.add(agent.mainConversationId)
    else if (returned.delete(agent.mainConversationId)) talks.delete(agent.mainConversationId)
})

const returned = new Set<string>()

/** Adds what was said before the first event the page has. */
export async function older(conversationId: string) {
  const now = talks.get(conversationId)
  const before = now?.get()?.events[0]?.id
  if (!now || before === undefined) return
  const { events, more } = await talk.listEvents({ conversationId, before })
  const have = now.get()
  if (have?.events[0]?.id === before) now.set({ events: [...events, ...have.events], more })
}

const outboxKey = "letterati.outbox"
const outbox = store<Sent[]>(readOutbox(recall(outboxKey)))

/** What the core shows need not wait any longer. */
function arrived(events: Event[]) {
  const ids = new Set(events.map((e) => e.sentId))
  if (outbox.get().some((s) => ids.has(s.id))) put(outbox.get().filter((s) => !ids.has(s.id)))
}

function put(next: Sent[]) {
  outbox.set(next)
  keep(outboxKey, next.length > 0 ? JSON.stringify(next) : undefined)
}

export const useOutbox = (conversationId: string | undefined) =>
  outbox.use().filter((s) => s.conversationId === conversationId)

/** As the core counts it. */
const longest = 50_000

/** Says something, and reports false when it is too long for that. Until it
 * has arrived it stands in the outbox. */
export function say(conversationId: string, words: string) {
  const text = words.trim()
  if ([...text].length > longest) return false
  void send({ id: crypto.randomUUID(), conversationId, text, at: Date.now(), failed: false })
  return true
}

/** The id stays the same, so it is heard once even if only the core's answer
 * got lost. */
export async function send(s: Sent) {
  const others = outbox.get().filter((o) => o.id !== s.id)
  put([...others, { ...s, failed: false }])
  try {
    await talk.say({ conversationId: s.conversationId, id: s.id, text: s.text, timeZone: zone })
  } catch {
    put(outbox.get().map((o) => (o.id === s.id ? { ...o, failed: true } : o)))
  }
}

export const discard = (id: string) => put(outbox.get().filter((s) => s.id !== id))

/** What is being written, and not sent yet. */
export const words = preference<string>(
  "letterati.words",
  (kept) => kept ?? "",
  () => {},
)

/** Whether the home page still is the first letter: until the user answers
 * the agent's first words. Nothing until that is known. */
export function useMeeting(): boolean | undefined {
  const agents = useAgents()
  const agent = agents?.[0]
  const now = useTalk(agent?.awake ? agent.mainConversationId : undefined)
  const sent = useOutbox(agent?.mainConversationId)
  if (!agents) return undefined
  if (!agent?.awake) return true
  if (!now) return undefined
  return !now.more && sent.length === 0 && !now.events.some((e) => e.sentId)
}
