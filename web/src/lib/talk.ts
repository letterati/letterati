import { Code, ConnectError, createClient } from "@connectrpc/connect"

import { m } from "@/paraglide/messages"
import type { Agent } from "@rpc/letterati/v1/agents_pb"
import {
  ConversationService,
  type Event,
  type Message,
  type Reaction,
} from "@rpc/letterati/v1/conversations_pb"
import type { Room } from "@rpc/letterati/v1/rooms_pb"

import { nameOf } from "./agents"
import { wholly } from "./coding"
import { listen, transport } from "./core"
import { bare, usedEmoji } from "./emoji"
import { locale } from "./look"
import type { Kept } from "./files"
import type { Joining } from "./joining"
import { joined, readOutbox, type Sent } from "./lines"
import { type Mark, sentMark } from "./marks"
import { keep, recall } from "./preference"
import { addPlaces } from "./places"
import {
  answered as wasAnswered,
  clicked,
  type Held,
  heard,
  refused as wasRefused,
  shown,
} from "./reactions"
import { putBackReply, type Reply } from "./reply"
import { api as rooms } from "./rooms"
import type { Heard } from "./steps"
import { fileWord, type Stuck, untagged } from "./stickers"
import { type Store, store } from "./store"
import { putBack } from "./uploads"
import { uuid } from "./uuid"
import { type Back, setCameBack, setWords } from "./words"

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

/** What was said at an event, and by which agent if it was one, if the page has
 * it. */
export function saidAt(conversationId: string, id: bigint): Heard | undefined {
  const event = talks
    .get(conversationId)
    ?.get()
    ?.events.find((e) => e.id === id)
  const by = event?.agentId ? nameOf(event.agentId) : undefined
  if (event?.body.case !== "message" || (event.agentId && !by)) return undefined
  const { text, files, emoji } = event.body.value
  // Files alone are known by their names.
  return { text: untagged(text, emoji) || files.map(fileWord).join(m.list_separator()), by }
}

/** What the stream told that messages say now, by their events. An answer that was on its way
 * then may still have what they said before. */
const edits = new Map<bigint, Message>()

const asEdited = (events: Event[]) =>
  events.map((e) => {
    const value = edits.get(e.id)
    return value && e.body.case === "message" && e.body.value !== value
      ? { ...e, body: { case: "message" as const, value } }
      : e
  })

/** What the stream tells of something that is there already. */
const changes = new Set<Event["body"]["case"]>(["reacted", "edited", "secretSettled"])

/** What happened while the latest of a conversation was on its way. */
const loading = new Map<string, Event[]>()

async function load(conversationId: string) {
  if (loading.has(conversationId)) return
  const meanwhile: Event[] = []
  loading.set(conversationId, meanwhile)
  const since = told
  try {
    const { events, more } = await talk.listEvents({ conversationId })
    talks.get(conversationId)?.set({ events: asEdited(joined(events, meanwhile)), more })
    arrived(events)
    listed(events, since)
  } catch {
    // The core's next word is the time for another try.
  } finally {
    loading.delete(conversationId)
  }
}

/** The agents' own conversations. One goes when the letter to its agent is
 * taken back; a room never does. */
let mains = new Set<string>()

listen(({ events: all, agents, lastEvent }) => {
  told = lastEvent
  for (const { id, body } of all)
    if (body.case === "reacted") hear(body.value.eventId, body.value.reactions, id)
    else if (body.case === "edited" && body.value.message)
      edits.set(body.value.eventId, body.value.message)
  // These change what is there and are nothing that anybody said.
  const events = all.filter((e) => !changes.has(e.body.case))
  const changed = events.length < all.length
  const were = mains
  mains = new Set(agents.map((a) => a.mainConversationId))
  for (const [id, now] of talks) {
    if (were.has(id) && !mains.has(id)) {
      talks.delete(id)
      continue
    }
    const more = events.filter((e) => e.conversationId === id)
    const have = now.get()
    if (have) {
      if (more.length > 0 || changed)
        now.set({ ...have, events: asEdited(joined(have.events, more)) })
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
  const since = told
  const { events, more } = await talk.listEvents({ conversationId, before })
  listed(events, since)
  const have = now.get()
  if (have?.events[0]?.id === before)
    now.set({ events: asEdited([...events, ...have.events]), more })
}

/** The last event the stream told of. What is asked for after that has it in it. */
let told = 0n

/** The reactions on messages, by the event of each. They are kept apart from what was
 * said, since they change and that does not. */
const reactions = store<ReadonlyMap<bigint, Held>>(new Map())
const holds = (event: bigint, held: Held) =>
  reactions.set(new Map(reactions.get()).set(event, held))
const hear = (event: bigint, sides: Reaction[], upTo: bigint) =>
  holds(event, heard(reactions.get().get(event), sides, upTo))

/** Takes in what is on messages that were asked for when the stream had told of all up to
 * an event. What it told since is newer. */
function listed(events: Event[], since: bigint) {
  const now = new Map(reactions.get())
  for (const { id, reactions: sides } of events)
    if (sides.length > 0 || now.has(id)) now.set(id, heard(now.get(id), sides, since))
  reactions.set(now)
}

/** What is on each message, and whether the last thing the user did there failed. */
export function useReactions() {
  const all = reactions.use()
  return (event: bigint) => ({
    sides: shown(all.get(event)),
    failed: !!all.get(event)?.failed,
  })
}

/** The calls about each message go one after another, so that putting an emoji on it and
 * taking it back reach the core in that order. */
const calls = new Map<bigint, Promise<void>>()
let clicks = 0

/** Puts an emoji of the user's on a message, or takes it back. It is seen at once, a custom
 * one by its picture. */
export function react(
  conversationId: string,
  eventId: bigint,
  one: string,
  on: boolean,
  picture?: Stuck,
) {
  const emoji = bare(one)
  const id = ++clicks
  const held = () => reactions.get().get(eventId)
  if (on) usedEmoji(emoji)
  holds(eventId, clicked(held(), { id, emoji: one, on, picture }))
  async function call() {
    try {
      const now = await talk.setReaction({ conversationId, eventId, emoji, on, timeZone: zone })
      holds(eventId, wasAnswered(held()!, id, now.reactions, now.lastEvent))
    } catch {
      holds(eventId, wasRefused(held()!, id))
    }
  }
  const mine = (calls.get(eventId) ?? Promise.resolve()).then(call)
  calls.set(eventId, mine)
  void mine.then(() => calls.get(eventId) === mine && calls.delete(eventId))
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

/** Whether a file of a message was cleared away, since nobody sent it for a
 * day. */
export const isGone = (error: unknown) => ConnectError.from(error).code === Code.Aborted

/** As the core counts it. */
const longest = 50_000

/** The message that words are a reply to, where they name those they are for and files, without
 * the space around them, and who comes into the room with them. */
export interface About {
  marks?: Mark[]
  reply?: Reply
  joining?: Joining
}

/** Says something, and to whom where there are several: to some of them, or with
 * `toAll` to everybody. It reports false when it is too long for that. Until it has
 * arrived it stands in the outbox. */
export function say(
  conversationId: string,
  words: string,
  to: string[],
  files: Kept[],
  toAll = false,
  { marks, reply, joining }: About = {},
) {
  const text = words.trim()
  if ([...text].length > longest) return false
  const at = Date.now()
  const about = { marks, reply, joining }
  void send({ id: uuid(), conversationId, text, files, to, toAll, ...about, at, failed: false })
  return true
}

/** The id stays the same, so it is heard once even if only the core's answer
 * got lost. */
export async function send(s: Sent) {
  const others = outbox.get().filter((o) => o.id !== s.id)
  put([...others, { ...s, failed: false }])
  try {
    const { conversationId, id, text, to, toAll, marks, reply, joining } = s
    const about = {
      marks: marks?.map(sentMark),
      replyTo: BigInt(reply?.event ?? 0),
      joiningAgentIds: joining?.agents,
      joiningCodingAgent: joining?.coding && {
        ...(await wholly(joining.coding)),
        language: locale.get(),
      },
    }
    const fileIds = s.files.map((f) => f.id)
    await talk.say({ conversationId, id, text, to, toAll, fileIds, ...about, timeZone: zone })
  } catch (error) {
    const { code } = ConnectError.from(error)
    if (s.joining && refused.has(code))
      return comesBack(s, code === Code.NotFound ? "directory" : "joining")
    if (s.to.length > 0 && code === Code.FailedPrecondition) return comesBack(s, "left")
    const gone = isGone(error)
    put(outbox.get().map((o) => (o.id === s.id ? { ...o, failed: true, gone } : o)))
  }
}

/** Where somebody was to come in with it, trying it again as it is would not help. */
const refused = new Set([
  Code.FailedPrecondition,
  Code.NotFound,
  Code.AlreadyExists,
  Code.InvalidArgument,
])

/** Whoever it was for has left meanwhile, or cannot come in. It goes back to where it
 * was written, so that the user can say it to somebody else. */
function comesBack({ id, conversationId, text, files, marks, reply }: Sent, why: Back) {
  const draft = `rooms/${conversationId}`
  discard(id)
  setWords(draft, (now) => [text, now].filter(Boolean).join("\n"))
  putBack(draft, files)
  addPlaces(
    draft,
    (marks ?? []).flatMap((one) => one.file ?? []),
  )
  if (reply) putBackReply(draft, reply)
  setCameBack(draft, why)
}

/** Has somebody in a room look now at what they have not seen. */
export const nudge = (roomId: string, memberId: string) =>
  rooms.nudge({ roomId, memberId, id: uuid(), timeZone: zone })

export const discard = (id: string) => put(outbox.get().filter((s) => s.id !== id))

/** The last event of each conversation that this page called read. */
const read = new Map<string, bigint>()

/** Tells the core that a conversation is read up to an event, and that tells every
 * page how much is left. */
export function markRead(conversationId: string, eventId: bigint) {
  if ((read.get(conversationId) ?? 0n) >= eventId) return
  read.set(conversationId, eventId)
  // Whoever sees it next tries again.
  talk.markRead({ conversationId, eventId }).catch(() => read.delete(conversationId))
}

/** Has all that was said in a room up to now count as read. */
export const readAll = ({ id, lastMessage }: Pick<Room, "id" | "lastMessage">) =>
  talk.markRead({ conversationId: id, eventId: lastMessage })

/** Whether an agent's page still is its first letter: until the user answers
 * its first words, or pauses it or says goodbye. So it is while there is no agent
 * yet. Nothing until that is known. */
export function useMeeting(agent: Agent | undefined): boolean | undefined {
  const now = useTalk(agent?.awake ? agent.mainConversationId : undefined)
  const sent = useOutbox(agent?.mainConversationId)
  if (!agent?.awake) return true
  if (!now) return undefined
  // What they say on a messaging platform was sent from no page.
  const answered = now.events.some(
    (e) =>
      (!e.agentId && e.body.case === "message") ||
      e.body.case === "paused" ||
      e.body.case === "parted",
  )
  return !now.more && sent.length === 0 && !answered
}
