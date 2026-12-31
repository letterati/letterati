import { create, type MessageInitShape } from "@bufbuild/protobuf"
import { type Timestamp, timestampFromMs, timestampMs } from "@bufbuild/protobuf/wkt"
import { createClient } from "@connectrpc/connect"
import { useQuery } from "@tanstack/react-query"

import {
  type ListTimelineRequestSchema,
  type ListTimelineResponse,
  type TimelineCall,
  type TimelineEntry,
  TimelineEntrySchema,
  type TimelineKind,
  type TimelineRoom,
  TimelineService,
  type Wake,
  WakeState,
} from "@rpc/letterati/v1/timeline_pb"

import { listen, transport } from "./core"
import { store } from "./store"

const api = createClient(TimelineService, transport)

/** Which part of a timeline one looks at. */
export interface Filter {
  /** One conversation; all of them without it. */
  conversationId?: string
  kind?: TimelineKind
  /** Nothing the agent came to know after this, in milliseconds. */
  until?: number
  /** The entry it is read from, and on from there. */
  step?: number
}

/** What was read of a timeline so far: one piece of it, without gaps. */
export interface Read {
  /** The newest first. */
  entries: TimelineEntry[]
  wakes: Map<bigint, Wake>
  /** Whether there is more on either side. */
  older: boolean
  newer: boolean
  rooms: TimelineRoom[]
}

/** On which side of what was read already an answer belongs. */
export type Side = "older" | "newer"

/** Adds an answer to what was read. An entry that is in both is taken from the
 * answer: a step may have had calls that were not done yet. */
export function add(read: Read | undefined, res: ListTimelineResponse, side: Side): Read {
  const entries = new Map(read?.entries.map((e) => [e.id, e]))
  for (const e of res.entries) entries.set(e.id, e)
  const wakes = new Map(read?.wakes)
  for (const w of res.wakes) wakes.set(w.id, w)
  return {
    entries: [...entries.values()].toSorted((a, b) => (a.id < b.id ? 1 : -1)),
    wakes,
    older: read && side === "newer" ? read.older : res.older,
    newer: read && side === "older" ? read.newer : res.newer,
    rooms: res.rooms,
  }
}

const unfinished = ({ state }: Wake) => state === WakeState.GOING || state === WakeState.WAITING

/** As many as the core tells of in one answer. */
const most = 60

/** Where to go on reading from, and which wakes to ask about again. A step with
 * calls that were not done is read again, for what became of them. */
export function onward({ entries, wakes }: Read) {
  const again = entries.findLast(
    ({ wake, body }) =>
      body.case === "step" && body.value.open.length > 0 && unfinished(wakes.get(wake)!),
  )
  return {
    after: again ? again.id - 1n : (entries[0]?.id ?? 0n),
    wakes: [...wakes.values()]
      .filter(unfinished)
      .map((w) => w.id)
      .toSorted((a, b) => (a < b ? 1 : -1))
      .slice(0, most),
  }
}

/** A wake with what was read of it, the oldest first. */
export interface Told {
  wake: Wake
  entries: TimelineEntry[]
  /** What it began or went on with was not read. */
  before: boolean
  after: boolean
}

/** The wakes that were read, the latest first. Those of several conversations
 * may have gone on side by side. */
export function byWake({ entries, wakes, newer }: Read, filtered: boolean): Told[] {
  const all = new Map<bigint, TimelineEntry[]>()
  for (const e of entries.toReversed()) {
    const had = all.get(e.wake)
    if (had) had.push(e)
    else all.set(e.wake, [e])
  }
  return [...all]
    .toSorted(([a], [b]) => (a < b ? 1 : -1))
    .map(([id, own]) => {
      const wake = wakes.get(id)!
      const steps = own.filter((e) => e.body.case === "step").length
      const before = !filtered && own[0]!.id !== id
      return {
        wake,
        entries: own,
        before,
        // Without the beginning nobody can tell which of the steps are missing.
        after: !filtered && newer && !before && steps < wake.steps,
      }
    })
}

/** The calls that programs made, by the call which ran each. That one is told of in a step
 * while it runs, and by itself once it is over. One whose program was not read is not here. */
export function byProgram(entries: TimelineEntry[]) {
  const all = new Map<TimelineCall, TimelineEntry[]>()
  entries.forEach((entry, i) => {
    const { body } = entry
    if (body.case !== "call" || !body.value.within) return
    const { within } = body.value
    const over = entries.slice(i).find((e) => e.body.case === "call" && e.body.value.id === within)
    const step = entries.slice(0, i).findLast((e) => e.body.case === "step")
    const ran =
      over?.body.case === "call"
        ? over.body.value
        : step?.body.case === "step"
          ? step.body.value.open.find((c) => c.id === within)
          : undefined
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

/** Reads a timeline, and follows it as long as anybody looks: what is new comes
 * by itself, unless one looks at an earlier time. */
export function follow(agentId: string, { conversationId, kind, until, step }: Filter) {
  type From = MessageInitShape<typeof ListTimelineRequestSchema>["from"]
  const ask = (from: From, wakes: bigint[] = []) =>
    api.listTimeline({ agentId, conversationId, kind, from, wakes })
  const reading = store<{ read?: Read; failed?: Side; busy?: Side }>({}, () => {
    following.add(refresh)
    refresh()
    return () => following.delete(refresh)
  })
  const got = (res: ListTimelineResponse, side: Side) =>
    reading.set({ ...reading.get(), read: add(reading.get().read, res, side), failed: undefined })

  async function catchUp() {
    const { read } = reading.get()
    if (!read) {
      const at: Timestamp | undefined = until === undefined ? undefined : timestampFromMs(until)
      if (step) return got(await ask({ case: "after", value: BigInt(step) - 1n }), "older")
      return got(await ask(at ? { case: "at", value: at } : { case: undefined }), "older")
    }
    if (read.newer) return undefined
    for (let rest = true; rest && following.has(refresh);) {
      const { after, wakes } = onward(reading.get().read!)
      // oxlint-disable-next-line no-await-in-loop -- each begins where the last one ended
      const res = await ask({ case: "after", value: after }, wakes)
      const known = reading.get().read!.entries[0]?.id
      got(res, "newer")
      rest = res.newer && reading.get().read!.entries[0]?.id !== known
    }
    return undefined
  }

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
        await catchUp()
      } catch {
        // The next thing the core tells is another try.
        if (!reading.get().read) reading.set({ ...reading.get(), failed: "newer" })
      }
      // oxlint-disable-next-line no-await-in-loop -- as above
      await new Promise((done) => setTimeout(done, pause))
    }
    running = false
  }

  /** Reads on, on one side of what is there. */
  async function more(side: Side) {
    const { read, busy } = reading.get()
    if (!read || busy) return
    reading.set({ ...reading.get(), busy: side, failed: undefined })
    try {
      const older = side === "older"
      got(
        await ask(
          older
            ? { case: "before", value: read.entries.at(-1)!.id }
            : { case: "after", value: read.entries[0]!.id },
        ),
        side,
      )
    } catch {
      reading.set({ ...reading.get(), failed: side })
    }
    reading.set({ ...reading.get(), busy: undefined })
  }

  /** Tries once more where nothing could be read. */
  function again() {
    reading.set({ ...reading.get(), failed: undefined })
    refresh()
  }

  return { reading, more, again }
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
