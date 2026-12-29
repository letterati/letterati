import type { Memory } from "@rpc/letterati/v1/memory_pb"

/** What an agent keeps and the user changes as well: the words, and which version they are. */
export type Kept = Pick<Memory, "text" | "version">

/** What is written on the page in its place: the words, and what they began from. */
export interface Writing {
  from: Kept
  to: string
  /** Somebody else has changed it since. */
  clash: boolean
}

export const begin = ({ text, version }: Kept): Writing => ({
  from: { text, version },
  to: text,
  clash: false,
})

const same = (a: string, b: string) => a.trim() === b.trim()

export const changed = ({ from, to }: Writing) => !same(from.text, to)

/** Goes on from what there is by now. What one has written stays. `sent` is what was
 * saved here last: finding that again is no clash. */
export function follow(now: Writing, latest: Kept, sent?: string): Writing {
  if (!changed(now) || same(now.to, latest.text)) return begin(latest)
  const known = same(latest.text, now.from.text) || (sent !== undefined && same(latest.text, sent))
  return { ...begin(latest), to: now.to, clash: now.clash || !known }
}
