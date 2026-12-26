import { timestampMs } from "@bufbuild/protobuf/wkt"

import type { Room } from "@rpc/letterati/v1/rooms_pb"

import { locale } from "./look"

/** What the page of the archived rooms is narrowed to, which its address keeps: the words
 * looked for, and a directory by its key (`placesOf`). */
export interface Narrowed {
  q?: string
  in?: string
}

/** Digits alone come out of an address as a number. */
const text = (value: unknown) => (typeof value === "number" ? String(value) : value)

export function narrowed(search: Record<string, unknown>): Narrowed {
  const [q, at] = [text(search.q), search.in]
  return {
    ...(typeof q === "string" && q.trim() && { q }),
    ...(typeof at === "string" && at && { in: at }),
  }
}

/** The words typed, each of which a room must have. */
export const wordsOf = (typed: string) => typed.toLowerCase().split(/\s+/).filter(Boolean)

/** The rooms with every word in their topic, their directory or the name of its Space. */
export function findRooms(rooms: Room[], words: string[]) {
  if (!words.length) return rooms
  return rooms.filter(({ topic, place }) => {
    const all = [topic, place?.directory, place?.spaceName].join("\n").toLowerCase()
    return words.every((word) => all.includes(word))
  })
}

/** A topic, cut where the words are found in it. */
export function piecesOf(topic: string, words: string[]) {
  const low = topic.toLowerCase()
  // A few letters are longer in lower case. Then nothing is where it seems to be.
  if (low.length !== topic.length) return [{ text: topic, found: false }]
  const found = Array.from({ length: topic.length }, () => false)
  for (const word of words)
    for (let at = low.indexOf(word); at >= 0; at = low.indexOf(word, at + 1))
      found.fill(true, at, at + word.length)
  const pieces: { text: string; found: boolean }[] = []
  for (const [at, one] of found.entries()) {
    const last = pieces.at(-1)
    if (last?.found === one) last.text += topic[at]
    else pieces.push({ text: topic[at]!, found: one })
  }
  return pieces
}

const archivedAt = ({ archivedAt: at }: Room) => (at ? timestampMs(at) : 0)

/** The time of day a room was archived at. */
export const clockOf = (room: Room) =>
  new Date(archivedAt(room)).toLocaleTimeString(locale.get(), {
    hour: "numeric",
    minute: "2-digit",
  })

/** Rooms, the one archived last first, by the days they were archived on. */
export function byDay(rooms: Room[], now = new Date()) {
  const days = Map.groupBy(rooms, (room) => new Date(archivedAt(room)).toDateString())
  return [...days.values()].map((all) => ({ day: nameOf(new Date(archivedAt(all[0]!)), now), all }))
}

function nameOf(day: Date, now: Date) {
  const relative = new Intl.RelativeTimeFormat(locale.get(), { numeric: "auto" })
  for (const back of [0, -1]) {
    const then = new Date(now.getFullYear(), now.getMonth(), now.getDate() + back)
    if (then.toDateString() !== day.toDateString()) continue
    const name = relative.format(back, "day")
    return name.charAt(0).toUpperCase() + name.slice(1)
  }
  return day.toLocaleDateString(locale.get(), {
    month: "long",
    day: "numeric",
    ...(day.getFullYear() !== now.getFullYear() && { year: "numeric" }),
  })
}

/** How the page was left for one of its rooms, to come back to the same place. */
let left: { top: number; search: Narrowed } = { top: 0, search: {} }
export const wasLeft = () => left
export function leave(at: typeof left = { top: 0, search: {} }) {
  left = at
}
