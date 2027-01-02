import { timestampMs } from "@bufbuild/protobuf/wkt"

import { m } from "@/paraglide/messages"
import {
  type Event,
  type Message,
  type Origin,
  Origin_By as By,
} from "@rpc/letterati/v1/conversations_pb"

import { isKept, type Kept, keptOf } from "./files"
import { type Joining, joiningOf } from "./joining"
import { type Mark, marksOf, toldMark } from "./marks"
import type { Quote } from "./quote"
import { type Reply, replyOf, toldReply } from "./reply"
import { type Stuck, stickerWord } from "./stickers"
import { sameDay } from "./same-day"

/** Something the user said that the core has not shown yet. */
export interface Sent {
  id: string
  conversationId: string
  text: string
  files: Kept[]
  /** Whom it is for, by their ids; none where there is only one. */
  to: string[]
  /** It is for everybody. */
  toAll: boolean
  /** Where the text names them, or files. */
  marks?: Mark[]
  /** Who comes into the room with it. */
  joining?: Joining
  reply?: Reply
  at: number
  failed: boolean
  /** It never will be sent: the core has a file of it no more. */
  gone?: boolean
}

/** Nobody waits any more for what an earlier page sent. If it did arrive, the
 * core shows it at once. */
export function readOutbox(kept: string | null): Sent[] {
  try {
    const found = JSON.parse(kept ?? "[]") as unknown
    if (!Array.isArray(found)) return []
    return (found as Partial<Sent>[]).flatMap((s) =>
      typeof s?.id === "string" &&
      typeof s.conversationId === "string" &&
      typeof s.text === "string" &&
      typeof s.at === "number"
        ? [
            {
              id: s.id,
              conversationId: s.conversationId,
              text: s.text,
              files: Array.isArray(s.files) ? s.files.filter(isKept) : [],
              to: Array.isArray(s.to) ? s.to.filter((id) => typeof id === "string") : [],
              toAll: s.toAll === true,
              marks: marksOf(s.marks),
              joining: joiningOf(s.joining),
              reply: replyOf(s.reply),
              at: s.at,
              failed: true,
            },
          ]
        : [],
    )
  } catch {
    return []
  }
}

/** What happened in a conversation, with what came since. The core may answer with an event
 * before its stream tells of it, and nothing is there twice. */
export function joined(events: Event[], more: Event[]) {
  const last = events.at(-1)?.id ?? 0n
  return [...events, ...more.filter((e) => e.id > last)]
}

/** One thing somebody said, or the letter, or what else happened. */
export interface Line {
  key: string
  /** The agent it is by; empty when it is by the user. */
  by: string
  own: boolean
  at: number
  event?: Event
  sent?: Sent
  /** What was said, or nothing but files if it is empty. Without it, it is
   * something else that happened: nobody said it, and it is only noted. */
  text?: string
  files: Kept[]
  /** The pictures of the custom emoji in the text. */
  emoji?: Stuck[]
  /** Where the text names those it is for, or files. */
  marks?: Mark[]
  /** The line of a file it is about, in an older message. */
  quote?: Quote
  /** What it is a reply to. */
  reply?: Reply
  /** Whom it is for, by their ids. */
  to: string[]
  toAll: boolean
  toUser: boolean
  /** Between the user and an agent alone, while somebody else is there. */
  whisper: boolean
  /** What came along and is not here: files by their names, or something that is
   * neither words nor a file. */
  lacks: string[]
  /** The one before it is by the same and for the same, which stands above it,
   * went to the same place, and nobody spoke in between. All of a run were said
   * within a few minutes of one day, since only its last one shows when. */
  follows: boolean
  /** None follows it, so it shows when it was said and where it went. */
  last: boolean
}

/** The turn of a coding agent that ended with it. */
export const turnOf = ({ event }: Pick<Line, "event">) =>
  event?.body.case === "message" ? event.body.value.turnId : ""

/** The messaging platform it was written on, or sent to as well. */
export const viaOf = ({ event }: Pick<Line, "event">) =>
  event?.body.case === "message" ? event.body.value.via : ""

/** Whether whoever sent it on a platform has changed it since. */
export const isEdited = ({ event }: Pick<Line, "event">) =>
  event?.body.case === "message" && event.body.value.edited

/** The topic of the group it was said in; empty where there is none. */
export const topicOf = ({ event }: Pick<Line, "event">) =>
  event?.body.case === "message" ? event.body.value.topic : ""

/** Where it was first, if it was only passed on. */
export const originOf = ({ event }: Pick<Line, "event">) =>
  event?.body.case === "message" ? event.body.value.forwardedFrom : undefined

/** In words, where a forwarded message was first. */
export function forwarded(from: Pick<Origin, "by" | "name" | "signature">, agent: string) {
  if (from.by === By.USER) return m.forwarded_from_you()
  const name = from.by === By.AGENT ? agent : from.name
  if (!name) return m.forwarded()
  return from.signature
    ? m.forwarded_from_signed({ name, signature: from.signature })
    : m.forwarded_from({ name })
}

/** In words, what a message had that is not here. */
export const lacking = ({ named, unshown }: Pick<Message, "named" | "unshown">) => [
  ...named.map(({ name, voice, sticker, emoji }) => {
    if (sticker) return m.sticker_unshown({ sticker: stickerWord(emoji) })
    if (voice) return m.contact_named_voice()
    return name ? m.contact_named({ name }) : m.contact_named_file()
  }),
  ...(unshown ? [m.contact_unshown()] : []),
]

type Bare = Omit<Line, "follows" | "last">

function bare(event: Event): Bare | undefined {
  const { body, agentId: by } = event
  const said = body.case === "letter" || body.case === "message" ? body.value.text : undefined
  const files = body.case === "message" ? body.value.files.map(keptOf) : []
  const lacks = body.case === "message" ? lacking(body.value) : []
  // Without words or files there is nothing to show.
  if ((said === "" && files.length === 0 && lacks.length === 0) || !body.case) return undefined
  return {
    // What was sent keeps its place on the page when it arrives.
    key: event.sentId || String(event.id),
    by,
    own: !by,
    at: event.at ? timestampMs(event.at) : 0,
    event,
    text: said,
    files,
    emoji: body.case === "message" ? body.value.emoji : undefined,
    marks: body.case === "message" ? body.value.marks.map(toldMark) : undefined,
    quote: body.case === "message" ? body.value.quote : undefined,
    reply:
      body.case === "message" && body.value.replyTo ? toldReply(body.value.replyTo) : undefined,
    to: body.case === "message" ? body.value.to : [],
    toAll: body.case === "message" && body.value.toAll,
    toUser: body.case === "message" && body.value.toUser,
    whisper: body.case === "message" && body.value.whisper,
    lacks,
  }
}

/** Has what somebody asks the user to enter stand below what they say of that, though they
 * asked first: below all they said until it was over, or somebody else spoke. */
function askedBelow(all: Bare[]) {
  const out = [...all]
  // From the end, so that several in a row stay in their order.
  for (let at = out.length - 1; at >= 0; at--) {
    const one = out[at]!
    if (one.event?.body.case !== "secret") continue
    const { settledAt } = one.event.body.value
    const until = settledAt ? timestampMs(settledAt) : Infinity
    let to = at
    for (let next = out[to + 1]; next; next = out[to + 1]) {
      if (next.own || next.by !== one.by || next.text === undefined || next.at >= until) break
      out[to++] = next
    }
    out[to] = one
  }
  return out
}

/** How long after its first message a run may go on. */
const runFor = 5 * 60 * 1000

export function lines(events: Event[], sent: Sent[]): Line[] {
  const all: Bare[] = [
    ...askedBelow(events.flatMap((event) => bare(event) ?? [])),
    ...sent.map((s) => ({
      key: s.id,
      by: "",
      own: true,
      at: s.at,
      sent: s,
      text: s.text,
      files: s.files,
      marks: s.marks,
      reply: s.reply,
      to: s.to,
      toAll: s.toAll,
      toUser: false,
      whisper: false,
      lacks: [],
    })),
  ]
  // When the run began that is being gone through.
  let began = 0
  const follows = all.map((line, i) => {
    const before = all[i - 1]
    const joins =
      !line.own &&
      before?.by === line.by &&
      line.text !== undefined &&
      before.text !== undefined &&
      // What a turn ended with stands under that turn.
      !turnOf(line) &&
      !turnOf(before) &&
      line.to.join() === before.to.join() &&
      line.toUser === before.toUser &&
      line.whisper === before.whisper &&
      // Where it went stands beside the time, once for all that follow.
      viaOf(line) === viaOf(before) &&
      topicOf(line) === topicOf(before) &&
      line.at - began <= runFor &&
      sameDay(line.at, before.at)
    if (!joins) began = line.at
    return joins
  })
  return all.map((line, i) => ({ ...line, follows: follows[i]!, last: !follows[i + 1] }))
}
