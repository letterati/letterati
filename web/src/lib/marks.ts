import type { Mark as Told } from "@rpc/letterati/v1/conversations_pb"

/** A file where a coding agent works, or a line of it, as the user saw it. */
export interface Place {
  /** From its directory if it is below it, or else whole. */
  path: string
  /** 0 for all of it. */
  line: number
  /** The line is there no more, and its number counts in the file as it was. */
  removed: boolean
}

export function placeOf(found: unknown): Place | undefined {
  const { path, line, removed } = (found ?? {}) as Partial<Place>
  return typeof path === "string" && typeof line === "number"
    ? { path, line, removed: removed === true }
    : undefined
}

/** A part of the user's words that names somebody the message is for, or a file, by where it
 * is in characters, as Letterati counts them, and not in the units of a string. */
export interface Mark {
  start: number
  end: number
  /** By their id; without one, and without a file, it names everybody. */
  who?: string
  file?: Place
}

/** Marks by the units of a string, as a search in it finds them, counted in characters. */
export function counted(text: string, marks: Mark[]): Mark[] {
  const upTo = (at: number) => Array.from(text.slice(0, at)).length
  return marks.map((one) => ({ ...one, start: upTo(one.start), end: upTo(one.end) }))
}

/** What is marked, by where that is in the units of a string. */
export interface Marked {
  from: number
  to: number
  file?: Place
}

export function placed(text: string, marks: Mark[] = []): Marked[] {
  if (marks.length === 0) return []
  const units = [0]
  for (const c of text) units.push(units.at(-1)! + c.length)
  return marks.flatMap(({ start, end, file }) => {
    const [from, to] = [units[start], units[end]]
    return from === undefined || to === undefined ? [] : [{ from, to, file }]
  })
}

export const toldMark = ({ start, end, of }: Told): Mark => ({
  start,
  end,
  who: of.case === "memberId" ? of.value : undefined,
  file: of.case === "place" ? placeOf(of.value) : undefined,
})

export const sentMark = ({ start, end, who, file }: Mark) => ({
  start,
  end,
  of: file
    ? { case: "place" as const, value: file }
    : who === undefined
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
          ? [{ start: one.start, end: one.end, who: one.who, file: placeOf(one.file) }]
          : [],
      )
    : undefined
