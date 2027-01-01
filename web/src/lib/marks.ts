import type { Mark as Told } from "@rpc/letterati/v1/conversations_pb"

/** A part of the user's words that names somebody the message is for, by where it is in
 * characters, as Letterati counts them, and not in the units of a string. */
export interface Mark {
  start: number
  end: number
  /** By their id; without one it names everybody. */
  who?: string
}

/** Marks by the units of a string, as a search in it finds them, counted in characters. */
export function counted(text: string, marks: Mark[]): Mark[] {
  const upTo = (at: number) => Array.from(text.slice(0, at)).length
  return marks.map((one) => ({ ...one, start: upTo(one.start), end: upTo(one.end) }))
}

/** Where marks are in the units of a string. */
export function placed(text: string, marks: Mark[] = []): [number, number][] {
  if (marks.length === 0) return []
  const units = [0]
  for (const c of text) units.push(units.at(-1)! + c.length)
  return marks.flatMap(({ start, end }) =>
    units[start] === undefined || units[end] === undefined ? [] : [[units[start], units[end]]],
  )
}

export const toldMark = ({ start, end, of }: Told): Mark => ({
  start,
  end,
  who: of.case === "memberId" ? of.value : undefined,
})

export const sentMark = ({ start, end, who }: Mark) => ({
  start,
  end,
  of:
    who === undefined
      ? { case: "everybody" as const, value: true }
      : { case: "memberId" as const, value: who },
})

/** What this browser kept of them, as far as it is still valid. */
export const marksOf = (kept: unknown): Mark[] | undefined =>
  Array.isArray(kept)
    ? (kept as Partial<Mark>[]).flatMap((one) =>
        typeof one?.start === "number" &&
        typeof one.end === "number" &&
        ["string", "undefined"].includes(typeof one.who)
          ? [{ start: one.start, end: one.end, who: one.who }]
          : [],
      )
    : undefined
