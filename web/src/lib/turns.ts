import { keepPreviousData, useQuery } from "@tanstack/react-query"
import { useEffect, useRef } from "react"

import {
  type CodingCompaction,
  type CodingStep,
  CodingStep_Kind as Kind,
  type CodingTurn,
} from "@rpc/letterati/v1/coding_agents_pb"

import { api } from "./coding"
import { listen } from "./core"
import { settledTurn } from "./live"
import { queries } from "./models"
import { type Store, store } from "./store"
import { useTalk } from "./talk"
import { behind, join, latest, put, type Turns } from "./weave"

interface Watched {
  now: Store<Turns | undefined>
  /** The turn that runs, and how far the core has told. */
  turn?: CodingTurn
  /** The compaction that is wanted or runs. */
  compaction?: CodingCompaction
  revision?: string
  /** The subagents that are at work, of whichever turn. */
  agents?: string
  busy?: boolean
  /** Something happened while the latest were on their way. */
  again?: boolean
  failed?: boolean
}

const rooms = new Map<string, Watched>()

export function watched(id: string) {
  let room = rooms.get(id)
  if (!room) {
    const now: Store<Turns | undefined> = store<Turns | undefined>(undefined, () => {
      if (!now.get()) void load(id)
      return () => {}
    })
    room = { now }
    rooms.set(id, room)
  }
  return room
}

/** With what goes on now as the core told it last. */
function current({ turn, compaction }: Watched, all: Turns): Turns {
  const now = turn ? put(all, turn) : all
  return compaction ? { ...now, compactions: latest(now.compactions, [compaction]) } : now
}

export async function load(id: string) {
  const room = watched(id)
  if (room.busy) {
    room.again = true
    return
  }
  room.busy = true
  do {
    room.again = false
    try {
      // oxlint-disable-next-line no-await-in-loop -- each asks for what the one before may have missed
      const all = join(room.now.get(), await api.listTurns({ roomId: id }))
      room.failed = false
      room.now.set(current(room, all))
    } catch {
      // The core's next word is the time for another try. Until then the words
      // are shown without the work.
      room.failed = true
      room.now.set(room.now.get() ?? current(room, { turns: [], more: false }))
    }
  } while (room.again)
  room.busy = false
}

listen(({ rooms: told }) => {
  for (const { id, codingAgent, formerCodingAgents } of told) {
    const room = rooms.get(id)
    // What one was at ends only after it was taken out.
    const all = [...formerCodingAgents, ...(codingAgent ? [codingAgent] : [])]
    if (!room || all.length === 0) continue
    const turn = codingAgent?.turn
    const revision = all.map((one) => `${one.id} ${one.revision}`).join()
    const agents = codingAgent?.tasks
      .flatMap(({ step }) => (step?.kind === Kind.AGENT ? step.id : []))
      .join()
    const was = room.turn?.id
    const over = !!room.compaction && room.compaction.id !== codingAgent?.compaction?.id
    room.turn = turn
    room.compaction = codingAgent?.compaction
    const now = room.now.get()
    if (now && (turn || room.compaction)) room.now.set(current(room, now))
    // The turn that runs is told with every word; any other is asked for, as when a
    // subagent of an earlier one has ended.
    const changed =
      revision !== room.revision && (over || agents !== room.agents || !(turn && turn.id === was))
    // The first ones may still be on their way, from before this.
    if ((now || room.busy) && (changed || room.failed)) void load(id)
    room.revision = revision
    room.agents = agents
  }
})

const fetching = new Set<string>()

async function older(id: string, before: string) {
  const { now } = watched(id)
  if (fetching.has(id)) return
  fetching.add(id)
  try {
    const { turns, more, compactions } = await api.listTurns({ roomId: id, before })
    const have = now.get()
    if (have?.turns[0]?.id === before)
      now.set({
        turns: [...turns, ...have.turns],
        more,
        compactions: [...compactions, ...(have.compactions ?? [])],
      })
  } catch {
    // Rather the words without the work than none of both.
    const have = now.get()
    if (have) now.set({ ...have, more: false })
  } finally {
    fetching.delete(id)
  }
}

/** What the coding agent of a room did, as far back as the words that are on
 * the page. */
export function useTurns(id: string) {
  const turns = watched(id).now.use()
  const first = useTalk(id)?.events[0]?.id
  const before = turns && behind(first, turns) ? turns.turns[0]?.id : undefined
  useEffect(() => {
    if (before) void older(id, before)
  }, [id, before])
  return turns
}

interface Steps {
  steps: CodingStep[]
  revision: bigint
  /** How far the core had told of the room when they were asked for. */
  known: bigint
}

/** Of what changed, each step takes the place it had. */
export function merge(have: CodingStep[], changed: CodingStep[]) {
  if (changed.length === 0) return have
  const steps = new Map(have.map((s) => [s.id, s]))
  for (const step of changed) steps.set(step.id, step)
  return [...steps.values()].toSorted((a, b) => Number(a.id - b.id))
}

/** The steps of a turn. They are asked for once they are shown, and after that
 * only what changed, whenever the core has told that something did. That may be
 * after the turn has ended: a subagent goes on, or it is only then known how a
 * command went. */
export function useSteps(
  { id: turnId }: Pick<CodingTurn, "id">,
  revision: bigint,
  /** Somebody sees them. */
  shown = true,
) {
  const queryKey = ["coding", "steps", turnId]
  const { data, error, isFetching, refetch } = useQuery({
    queryKey,
    queryFn: async ({ signal }): Promise<Steps> => {
      const now = queries.getQueryData<Steps>(queryKey)
      const next = await api.listSteps({ turnId, afterRevision: now?.revision ?? 0n }, { signal })
      return {
        steps: merge(now?.steps ?? [], next.steps),
        revision: next.revision,
        known: revision,
      }
    },
    enabled: shown,
    staleTime: Infinity,
    structuralSharing: false,
  })
  const asked = useRef<bigint>(undefined)
  const late = !!data && data.known !== revision
  useEffect(() => {
    if (data) settledTurn(turnId, data.known)
  }, [turnId, data])
  useEffect(() => {
    // One at a time: what changes meanwhile is asked for after it. What failed
    // is asked for again when there is something new.
    if (!shown || !late || isFetching || asked.current === revision) return
    asked.current = revision
    void refetch()
  }, [shown, late, isFetching, revision, refetch])
  return { steps: data?.steps, known: data?.known, error, retry: () => void refetch() }
}

/** All of a step, if the list has only its beginning. */
export function useStep(step: CodingStep) {
  const { data, error } = useQuery({
    // Another one in the list means that it has changed.
    queryKey: ["coding", "step", String(step.id), stamp(step)],
    queryFn: async ({ signal }) => (await api.getStep({ id: step.id }, { signal })).step ?? step,
    enabled: step.brief,
    staleTime: Infinity,
    placeholderData: keepPreviousData,
  })
  return { step: step.brief ? data : step, error }
}

const stamps = new WeakMap<CodingStep, number>()
let count = 0
function stamp(step: CodingStep) {
  let number = stamps.get(step)
  if (number === undefined) stamps.set(step, (number = ++count))
  return number
}
