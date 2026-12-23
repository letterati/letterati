import { timestampMs } from "@bufbuild/protobuf/wkt"

import type { Event } from "@rpc/letterati/v1/conversations_pb"

/** Something the user said that the core has not shown yet. */
export interface Sent {
  id: string
  conversationId: string
  text: string
  at: number
  failed: boolean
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
        ? [{ id: s.id, conversationId: s.conversationId, text: s.text, at: s.at, failed: true }]
        : [],
    )
  } catch {
    return []
  }
}

/** One thing somebody said, or the letter. */
export interface Line {
  key: string
  own: boolean
  at: number
  event?: Event
  sent?: Sent
  text: string
  /** The one before it is by the same, and nobody spoke in between. */
  follows: boolean
  /** The next one is by somebody else, or there is none yet. */
  last: boolean
}

const textOf = ({ body }: Event) =>
  body.case === "letter" || body.case === "message" ? body.value.text : ""

export function lines(events: Event[], sent: Sent[]): Line[] {
  const all = [
    ...events.flatMap((event) =>
      textOf(event)
        ? [
            {
              // What was sent keeps its place on the page when it arrives.
              key: event.sentId || String(event.id),
              own: !event.agentId,
              at: event.at ? timestampMs(event.at) : 0,
              event,
              text: textOf(event),
            },
          ]
        : [],
    ),
    ...sent.map((s) => ({ key: s.id, own: true, at: s.at, sent: s, text: s.text })),
  ]
  return all.map((line, i) => ({
    ...line,
    follows: !line.own && all[i - 1]?.own === false,
    last: line.own || all[i + 1]?.own !== false,
  }))
}
