import { timestampMs } from "@bufbuild/protobuf/wkt"

import type { CodingCompaction, CodingTurn } from "@rpc/letterati/v1/coding_agents_pb"

import { type Line, turnOf } from "./lines"
import { sameDay } from "./same-day"

export interface Turns {
  /** The oldest first. */
  turns: CodingTurn[]
  /** There are others before the first of them. */
  more: boolean
  /** How the conversation of a coding agent was made shorter meanwhile, in their order. */
  compactions?: CodingCompaction[]
}

/** Each as it was told last. */
export const latest = (have: CodingCompaction[] = [], told: CodingCompaction[] = []) => [
  ...have.filter((h) => !told.some((t) => t.id === h.id)),
  ...told,
]

/** A turn as it stands now. */
export function put(have: Turns, turn: CodingTurn): Turns {
  const at = have.turns.findIndex((t) => t.id === turn.id)
  return {
    ...have,
    turns: at < 0 ? [...have.turns, turn] : have.turns.with(at, turn),
  }
}

/** The latest turns, behind those that are known already. When none is among
 * both, there may be others in between, and what was known goes. */
export function join(have: Turns | undefined, told: Turns): Turns {
  const at = have?.turns.findIndex((t) => t.id === told.turns[0]?.id) ?? -1
  if (!have || at < 0) return told
  return {
    turns: [...have.turns.slice(0, at), ...told.turns],
    more: at > 0 ? have.more : told.more,
    compactions: latest(have.compactions, told.compactions),
  }
}

export type Row =
  | { line: Line; turn?: undefined; compaction?: undefined }
  | { turn: CodingTurn; line?: undefined; compaction?: undefined }
  | { compaction: CodingCompaction; line?: undefined; turn?: undefined }

/** Puts the turns among what was said: each behind the event it is to stand
 * behind and before the words it ended with, and the one that runs at the end.
 * Where one of the two begins later than the other, what is older of the other
 * waits, so that nothing is added in the middle of what one is reading. A compaction
 * stands where it began, and one that has yet to begin behind all else. */
export function weave(lines: Line[], more: boolean, known: Turns): Row[] {
  const from = known.more ? (known.turns[0]?.afterEvent ?? 0n) : 0n
  const said = lines.filter((l) => !l.event || l.event.id > from)
  const first = said[0]?.event?.id ?? 0n
  const ends = new Set(said.map(turnOf))
  const turns = known.turns.filter(
    (t) => !more || !t.afterEvent || t.afterEvent >= first || ends.has(t.id),
  )

  const rows: Row[] = []
  let next = 0
  for (const line of said) {
    for (let turn = turns[next]; turn; turn = turns[++next]) {
      const { id, afterEvent } = turn
      // What was sent and has not arrived is newer than any turn that ended.
      // One that is over, but not known to be, stands before its words at
      // least.
      const before = afterEvent
        ? !line.event || afterEvent < line.event.id
        : !!id && turnOf(line) === id
      if (!before) break
      rows.push({ turn })
    }
    rows.push({ line })
  }
  rows.push(...turns.slice(next).map((turn) => ({ turn })))

  for (const compaction of known.compactions ?? []) {
    const { afterEvent } = compaction
    if (afterEvent && ((known.more && afterEvent < from) || (more && afterEvent < first))) continue
    // From the end, where most of them are looked for.
    const above = afterEvent ? rows.findLastIndex((row) => isBefore(row, compaction)) : rows.length
    rows.splice(above + 1, 0, { compaction })
  }
  return rows
}

/** Whether something was there when a compaction began. */
function isBefore({ line, turn, compaction }: Row, { afterEvent, beganAt }: CodingCompaction) {
  if (line) return !!line.event && line.event.id <= afterEvent
  if (compaction) return !!compaction.afterEvent && compaction.afterEvent <= afterEvent
  if (turn.afterEvent !== afterEvent) return !!turn.afterEvent && turn.afterEvent < afterEvent
  // Neither is followed by words, so the time decides.
  return !!turn.startedAt && !!beganAt && timestampMs(turn.startedAt) <= timestampMs(beganAt)
}

/** When a row is from: a turn from when it ended, which is what its line says. */
const atOf = ({ line, turn, compaction }: Row) => {
  if (line) return line.at
  const at = turn ? (turn.endedAt ?? turn.startedAt) : compaction.beganAt
  return at && timestampMs(at)
}

/** Which rows a new day begins with, and a moment of it. The times of the messages leave
 * the day out. Above the first row there is one only for another day than today. */
export function days(rows: Row[], now = Date.now()): Map<number, number> {
  const all = new Map<number, number>()
  let last: number | undefined
  rows.forEach((row, i) => {
    const at = atOf(row)
    // Nothing goes back to a day that is over.
    if (at === undefined || (last !== undefined && at < last)) return
    if (!sameDay(at, last ?? now)) all.set(i, at)
    last = at
  })
  return all
}

/** Whether there are turns to ask for, to go with the words that are there. */
export const behind = (first: bigint | undefined, { turns, more }: Turns) =>
  more && first !== undefined && !!turns[0]?.afterEvent && turns[0].afterEvent >= first
