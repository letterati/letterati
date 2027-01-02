import { create, type MessageInitShape } from "@bufbuild/protobuf"
import { type Timestamp, timestampFromMs, timestampMs } from "@bufbuild/protobuf/wkt"
import { createClient } from "@connectrpc/connect"
import { useQuery } from "@tanstack/react-query"

import {
  type ListWakesRequestSchema,
  type ListWakesResponse,
  type TimelineCall,
  type TimelineEntry,
  TimelineEntrySchema,
  type TimelineRoom,
  TimelineService,
  type ToldWake,
  type Wake,
  WakesOnly,
  WakeState,
} from "@rpc/letterati/v1/timeline_pb"

import { listen, transport } from "./core"
import { store } from "./store"

const api = createClient(TimelineService, transport)

/** Which of an agent's wakes one looks at. */
export interface Filter {
  /** Those in one conversation; in all of them without it. */
  conversationId?: string
  only?: WakesOnly
  /** None that began after this, in milliseconds. */
  until?: number
}

/** What was read of the list of wakes so far: one piece of it, without gaps. */
export interface Listed {
  /** The latest first. */
  wakes: ToldWake[]
  /** Where to go on from on either side; 0 where there is no more. */
  before: bigint
  after: bigint
  rooms: TimelineRoom[]
  /** The wake that the entry belongs to which it was read for; 0 without one. */
  of: bigint
}

/** On which side of what was read already an answer belongs. */
export type Side = "older" | "newer"

const idOf = (told: ToldWake) => told.wake!.id
const unfinished = ({ state }: Wake) => state === WakeState.GOING || state === WakeState.WAITING

/** Adds an answer to what was read. A wake that is in both is taken from the answer: it may
 * have gone on. Without a side the answer is the latest page, and when that does not reach
 * down to what was read, it takes the place of that. */
export function add(read: Listed | undefined, res: ListWakesResponse, side?: Side): Listed {
  const { wakes, before, after, rooms } = res
  const of = read?.of ?? res.of
  const newest = read?.wakes[0]
  if (!read || (!side && newest && before > 0n && !wakes.some((w) => idOf(w) <= idOf(newest))))
    return { wakes, before, after, rooms, of }
  const all = new Map(read.wakes.map((w) => [idOf(w), w]))
  for (const w of wakes) all.set(idOf(w), w)
  return {
    wakes: [...all.values()].toSorted((a, b) => (idOf(a) < idOf(b) ? 1 : -1)),
    before: side === "older" ? before : read.before,
    after: side === "older" ? read.after : after,
    rooms,
    of,
  }
}

/** One wake with what was read of it, the oldest first. */
export interface Opened {
  wake: Wake
  entries: TimelineEntry[]
}

/** After which entry to read on in a wake that is not over. A step with calls that were not
 * done is read again, for what became of them. */
export function onward({ entries }: Opened) {
  const again = entries.find(({ id, body }) => {
    if (body.case !== "step") return false
    const done = answered(entries, id)
    return body.value.open.some((c) => !done.has(c.id))
  })
  return again ? again.id - 1n : (entries.at(-1)?.id ?? 0n)
}

/** The calls of a step that something came back of. That is there before the step is read
 * again. Some providers count them anew in each step. */
export function answered(entries: TimelineEntry[], step: bigint) {
  const from = entries.findIndex((e) => e.id === step) + 1
  const next = entries.findIndex((e, i) => i >= from && e.body.case === "step")
  return new Set(
    entries
      .slice(from, next < 0 ? undefined : next)
      .flatMap(({ body }) => (body.case === "call" && !body.value.within ? [body.value.id] : [])),
  )
}

/** One thing in a wake: something the agent heard or was told, or a step with all that it
 * did in that. */
export interface Part {
  id: bigint
  entry: TimelineEntry
  /** What came of a step: its calls, what was said, and the summary that ends a nap. */
  did: TimelineEntry[]
  /** A call failed, or the answer was cut off. */
  troubled: boolean
}

/** Takes a wake apart. What a program called is not here, but with the call that ran it. */
export function partsOf(entries: TimelineEntry[]): Part[] {
  const within = new Set([...byProgram(entries).values()].flat())
  const all: Part[] = []
  let step: Part | undefined
  for (const entry of entries) {
    const { body } = entry
    const failed = body.case === "call" && body.value.failed
    if (failed && step) step.troubled = true
    if (within.has(entry)) continue
    const follows =
      body.case === "call" || body.case === "said" || (body.case === "summary" && body.value.nap)
    if (follows && step) {
      step.did.push(entry)
      continue
    }
    const part = {
      id: entry.id,
      entry,
      did: [],
      troubled: failed || (body.case === "step" && body.value.cut),
    }
    if (body.case === "step") step = part
    all.push(part)
  }
  return all
}

/** The one that an entry belongs to. */
export const partOf = (parts: Part[], id: bigint) =>
  parts.find((p) => p.id === id || p.did.some((e) => e.id === id)) ??
  parts.findLast((p) => p.id < id)

/** A wake with what was read of it, the oldest first. */
export interface Told {
  wake: Wake
  entries: TimelineEntry[]
}

/** The wakes that some entries are of, the first one first. */
export function byWake(entries: TimelineEntry[], wakes: Wake[]): Told[] {
  const sorted = entries.toSorted((a, b) => (a.id < b.id ? -1 : 1))
  return wakes
    .toSorted((a, b) => (a.id < b.id ? -1 : 1))
    .map((wake) => ({ wake, entries: sorted.filter((e) => e.wake === wake.id) }))
}

/** The calls that programs made, by the call which ran each. That one is told of in a step
 * while it runs, and by itself once it is over, or goes on in the background. One whose program
 * was not read is not here. */
export function byProgram(entries: TimelineEntry[]) {
  const all = new Map<TimelineCall, TimelineEntry[]>()
  entries.forEach((entry, i) => {
    const { body } = entry
    if (body.case !== "call" || !body.value.within) return
    const { within } = body.value
    const named = ({ body: of }: TimelineEntry) =>
      of.case === "call"
        ? [of.value].find((c) => c.id === within)
        : of.case === "step"
          ? of.value.open.find((c) => c.id === within)
          : undefined
    const over = entries.slice(i).find((e) => e.body.case === "call" && named(e))
    const last = over ?? entries.slice(0, i).findLast((e) => named(e))
    const ran = last && named(last)
    if (!ran) return
    const had = all.get(ran)
    if (had) had.push(entry)
    else all.set(ran, [entry])
  })
  return all
}

const following = new Set<() => void>()
listen(() => {
  for (const refresh of following) refresh()
})

/** The core tells of every change there is in it, sometimes many in a second. */
const pause = 1000

/** Something that is read once anybody looks at it, and again whenever the core tells of a
 * change, one after another. */
function kept<T extends { failed?: unknown }>(
  value: T,
  read: (looks: () => boolean) => Promise<void>,
  failed: () => void,
) {
  const reading = store<T>(value, () => {
    following.add(refresh)
    refresh()
    return () => following.delete(refresh)
  })
  let due = false
  let running = false
  function refresh() {
    due = true
    if (!running) void run()
  }
  async function run() {
    running = true
    while (due && following.has(refresh)) {
      due = false
      try {
        // oxlint-disable-next-line no-await-in-loop -- one after another is the point
        await read(() => following.has(refresh))
      } catch {
        // The next thing the core tells is another try.
        failed()
      }
      // oxlint-disable-next-line no-await-in-loop -- as above
      await new Promise((done) => setTimeout(done, pause))
    }
    running = false
  }
  /** Tries once more where nothing could be read. */
  function again() {
    reading.set({ ...reading.get(), failed: undefined })
    refresh()
  }
  return { reading, again }
}

/** Reads the list of an agent's wakes, and follows it as long as anybody looks: what is new
 * comes by itself, unless one looks at an earlier time. entry is one whose wake is to be
 * among them. */
export function followWakes(
  agentId: string,
  { conversationId, only, until }: Filter,
  entry?: number,
) {
  type From = MessageInitShape<typeof ListWakesRequestSchema>["from"]
  const ask = (from: From) => api.listWakes({ agentId, conversationId, only, from })
  const { reading, again } = kept<{ read?: Listed; failed?: Side; busy?: Side }>(
    {},
    async () => {
      const { read } = reading.get()
      if (read?.after) return
      const at: Timestamp | undefined = until === undefined ? undefined : timestampFromMs(until)
      const from: From = read
        ? { case: undefined }
        : entry
          ? { case: "entry", value: BigInt(entry) }
          : at
            ? { case: "at", value: at }
            : { case: undefined }
      const res = await ask(from)
      reading.set({ ...reading.get(), read: add(reading.get().read, res), failed: undefined })
    },
    () => {
      if (!reading.get().read) reading.set({ ...reading.get(), failed: "newer" })
    },
  )

  /** Reads on, on one side of what is there. */
  async function more(side: Side) {
    const { read, busy } = reading.get()
    if (!read || busy) return
    reading.set({ ...reading.get(), busy: side, failed: undefined })
    try {
      const res = await ask(
        side === "older"
          ? { case: "before", value: read.before }
          : { case: "after", value: read.after },
      )
      reading.set({ ...reading.get(), read: add(reading.get().read, res, side) })
    } catch {
      reading.set({ ...reading.get(), failed: side })
    }
    reading.set({ ...reading.get(), busy: undefined })
  }

  return { reading, more, again }
}

/** Reads one wake to its end, and follows it until it is over. */
export function followWake(agentId: string, entry: bigint) {
  const { reading, again } = kept<{ read?: Opened; whole?: boolean; failed?: boolean }>(
    {},
    async (looks) => {
      const { read, whole } = reading.get()
      if (read && whole && !unfinished(read.wake)) return
      let after = read ? onward(read) : 0n
      do {
        // oxlint-disable-next-line no-await-in-loop -- each begins where the last one ended
        const res = await api.getWake({ agentId, entry, after })
        const all = new Map(reading.get().read?.entries.map((e) => [e.id, e]))
        for (const e of res.entries) all.set(e.id, e)
        after = res.next
        reading.set({
          read: {
            wake: res.wake!,
            entries: [...all.values()].toSorted((a, b) => (a.id < b.id ? -1 : 1)),
          },
          whole: after === 0n,
        })
      } while (after > 0n && looks())
    },
    () => reading.set({ ...reading.get(), failed: true }),
  )
  return { reading, again }
}

/** One entry with all of its texts, once somebody wants to read them. */
export const useWhole = (agentId: string, id: bigint, wanted: boolean) =>
  useQuery({
    queryKey: ["timeline", agentId, String(id)],
    queryFn: async ({ signal }) => {
      const { entry } = await api.getTimelineEntry({ agentId, id }, { signal })
      return entry ?? create(TimelineEntrySchema)
    },
    enabled: wanted,
    // What happened stays as it was.
    staleTime: Infinity,
  })

export const at = (e: { at?: Timestamp }) => (e.at ? timestampMs(e.at) : 0)

/** What a call was given, in one line. */
export const given = ({ arguments: all }: TimelineCall) =>
  all
    .map(({ value }) => value?.text.trim().replaceAll(/\s+/g, " "))
    .filter(Boolean)
    .join(" · ")
