import { timestampMs } from "@bufbuild/protobuf/wkt"

import type { Event } from "@rpc/letterati/v1/conversations_pb"

import { isKept, type Kept, keptOf } from "./files"
import { type Quote, quoteOf } from "./quote"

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
  /** The line of a file it is about. */
  quote?: Quote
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
              quote: quoteOf(s.quote),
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
  /** The line of a file it is about. */
  quote?: Quote
  /** Whom it is for, by their ids. */
  to: string[]
  toAll: boolean
  toUser: boolean
  /** The one before it is by the same and for the same, which stands above it,
   * went to the same place, and nobody spoke in between. */
  follows: boolean
  /** The next one is by somebody else, or there is none yet. */
  last: boolean
}

/** The turn of a coding agent that ended with it. */
export const turnOf = ({ event }: Pick<Line, "event">) =>
  event?.body.case === "message" ? event.body.value.turnId : ""

/** The messaging platform it was written on, or sent to as well. */
export const viaOf = ({ event }: Pick<Line, "event">) =>
  event?.body.case === "message" ? event.body.value.via : ""

type Bare = Omit<Line, "follows" | "last">

function bare(event: Event): Bare | undefined {
  const { body, agentId: by } = event
  const said = body.case === "letter" || body.case === "message" ? body.value.text : undefined
  const files = body.case === "message" ? body.value.files.map(keptOf) : []
  // Without words or files there is nothing to show.
  if ((said === "" && files.length === 0) || !body.case) return undefined
  return {
    // What was sent keeps its place on the page when it arrives.
    key: event.sentId || String(event.id),
    by,
    own: !by,
    at: event.at ? timestampMs(event.at) : 0,
    event,
    text: said,
    files,
    quote: body.case === "message" ? body.value.quote : undefined,
    to: body.case === "message" ? body.value.to : [],
    toAll: body.case === "message" && body.value.toAll,
    toUser: body.case === "message" && body.value.toUser,
  }
}

export function lines(events: Event[], sent: Sent[]): Line[] {
  const all: Bare[] = [
    ...events.flatMap((event) => bare(event) ?? []),
    ...sent.map((s) => ({
      key: s.id,
      by: "",
      own: true,
      at: s.at,
      sent: s,
      text: s.text,
      files: s.files,
      quote: s.quote,
      to: s.to,
      toAll: s.toAll,
      toUser: false,
    })),
  ]
  const follows = all.map((line, i) => {
    const before = all[i - 1]
    return (
      !line.own &&
      before?.by === line.by &&
      line.text !== undefined &&
      before.text !== undefined &&
      // What a turn ended with stands under that turn.
      !turnOf(line) &&
      !turnOf(before) &&
      line.to.join() === before.to.join() &&
      line.toUser === before.toUser &&
      // Where it went stands beside the time, once for all that follow.
      viaOf(line) === viaOf(before)
    )
  })
  return all.map((line, i) => ({ ...line, follows: follows[i]!, last: !follows[i + 1] }))
}
