import type { Reaction } from "@rpc/letterati/v1/conversations_pb"

import { hasEmoji, sameEmoji } from "./emoji"
import type { Stuck } from "./stickers"

/** All that one of them has on a message; without an id it is the user. */
export type Side = Pick<Reaction, "agentId" | "emoji"> & {
  /** The pictures of the custom ones. */
  files?: Stuck[]
}

/** Something the user pressed that the core has not answered yet. */
interface Click {
  id: number
  emoji: string
  on: boolean
  /** Of a custom one that was not there before. */
  picture?: Stuck
}

/** What is known of the reactions on one message: what the core said last, and on top of
 * it what the user pressed since. One that fails is only taken off again, so that nothing
 * the core said meanwhile is undone with it. */
export interface Held {
  sides: Side[]
  /** The last event that this has in it. The core's words come over a stream and as
   * answers to calls, which overtake one another, and this tells which is newer. */
  upTo: bigint
  clicks: Click[]
  /** The last one the user pressed did not work. */
  failed: boolean
}

const nothing: Held = { sides: [], upTo: 0n, clicks: [], failed: false }

export const ownOf = (sides: Side[]) => sides.find((s) => !s.agentId)?.emoji ?? []

function pressed(sides: Side[], { emoji, on, picture }: Click): Side[] {
  const own = ownOf(sides)
  if (hasEmoji(own, emoji) === on) return sides
  const left = on ? [...own, emoji] : own.filter((e) => !sameEmoji(e, emoji))
  const others = sides.filter((s) => s.agentId)
  if (left.length === 0) return others
  const had = sides.find((s) => !s.agentId)?.files
  return [...others, { agentId: "", emoji: left, files: picture ? [...(had ?? []), picture] : had }]
}

/** What is on a message as the user sees it, theirs last: putting one on moves nobody
 * else's. */
export const shown = ({ sides, clicks }: Held = nothing): Side[] =>
  clicks.reduce(pressed, sides).toSorted((a, b) => Number(!a.agentId) - Number(!b.agentId))

/** The core says what is on it, with all that happened up to an event. */
export const heard = (held: Held = nothing, sides: Side[], upTo: bigint): Held =>
  upTo < held.upTo ? held : { ...held, sides, upTo }

export const clicked = (held: Held = nothing, click: Click): Held => ({
  ...held,
  clicks: [...held.clicks, click],
  failed: false,
})

const over = (held: Held, id: number): Held => ({
  ...held,
  clicks: held.clicks.filter((c) => c.id !== id),
})

/** The answer to a click, which has it in it. */
export const answered = (held: Held, id: number, sides: Side[], upTo: bigint) =>
  heard(over(held, id), sides, upTo)

export const refused = (held: Held, id: number): Held => ({ ...over(held, id), failed: true })
