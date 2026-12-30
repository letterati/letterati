import { create } from "@bufbuild/protobuf"
import type { Timestamp } from "@bufbuild/protobuf/wkt"
import { useSyncExternalStore } from "react"

import {
  CodingState as State,
  type CodingStep,
  CodingStep_Kind as StepKind,
  CodingStepSchema,
} from "@rpc/letterati/v1/coding_agents_pb"
import type { Room } from "@rpc/letterati/v1/rooms_pb"
import { type LiveItem, LiveItem_Kind as LiveKind } from "@rpc/letterati/v1/system_pb"

export { LiveKind }

/** One ephemeral streaming item as the page holds it. */
export interface LiveEntry {
  conversationId: string
  authorId: string
  turnId: string
  key: string
  parent: string
  kind: LiveKind
  text: string
  startedAt?: Timestamp
  /** Ended on the server, kept briefly until durable ListSteps catches up to untilRevision. */
  settling?: boolean
  untilRevision?: bigint
}

const empty: readonly LiveEntry[] = []

const active = new Map<string, LiveEntry>()
const settling = new Map<string, LiveEntry>()
/** Latest codingAgent revision known per conversationId, for settling handoff. */
const revisions = new Map<string, bigint>()
/** Cached immutable snapshots per turnId, rebuilt only when that turn changes. */
const snapshots = new Map<string, readonly LiveEntry[]>()
const turnListeners = new Map<string, Set<() => void>>()

const idOf = ({
  conversationId,
  turnId,
  key,
}: Pick<LiveItem, "conversationId" | "turnId" | "key">) => `${conversationId}\0${turnId}\0${key}`

function notify(turns: Iterable<string>) {
  for (const turnId of turns) {
    snapshots.delete(turnId)
    const set = turnListeners.get(turnId)
    if (set) for (const fn of set) fn()
  }
}

function isStepKind(kind: LiveKind) {
  return kind === LiveKind.THOUGHT || kind === LiveKind.WORDS
}

function settle(entry: LiveEntry, untilRevision: bigint) {
  if (!entry.turnId || !isStepKind(entry.kind)) return
  settling.set(idOf(entry), { ...entry, settling: true, untilRevision })
}

/** Updates the live store from a WatchResponse. Full responses replace the active
 * set; liveOnly responses apply incremental deltas and removals. */
export function hearLive(items: readonly LiveItem[], liveOnly: boolean, rooms?: readonly Room[]) {
  const dirty = new Set<string>()
  if (!liveOnly && rooms) {
    for (const r of rooms) {
      if (r.codingAgent) revisions.set(r.id, r.codingAgent.revision)
    }
  }
  if (!liveOnly) {
    const next = new Map<string, LiveEntry>()
    for (const it of items) {
      if (it.ended) continue
      const id = idOf(it)
      next.set(id, {
        conversationId: it.conversationId,
        authorId: it.authorId,
        turnId: it.turnId,
        key: it.key,
        parent: it.parent,
        kind: it.kind,
        text: it.text,
        startedAt: it.startedAt,
      })
      settling.delete(id)
    }
    for (const [id, prev] of active) {
      const cur = next.get(id)
      if (!cur) {
        dirty.add(prev.turnId)
        settle(prev, revisions.get(prev.conversationId) ?? 0n)
      } else if (cur.text !== prev.text || cur.kind !== prev.kind || cur.parent !== prev.parent) {
        dirty.add(prev.turnId)
      }
    }
    for (const [id, cur] of next) {
      if (!active.has(id)) dirty.add(cur.turnId)
    }
    // Clamp any settling entries that ended on a liveOnly frame before this full snapshot.
    for (const [id, s] of settling) {
      const rev = revisions.get(s.conversationId)
      if (rev !== undefined && s.untilRevision !== undefined && s.untilRevision > rev) {
        settling.set(id, { ...s, untilRevision: rev })
        dirty.add(s.turnId)
      }
    }
    active.clear()
    for (const [id, cur] of next) active.set(id, cur)
    if (dirty.size > 0) notify(dirty)
    return
  }

  for (const it of items) {
    const id = idOf(it)
    if (it.ended) {
      const prev = active.get(id)
      if (prev) {
        active.delete(id)
        const rev = revisions.get(prev.conversationId) ?? 0n
        settle(prev, rev + 1n)
        dirty.add(prev.turnId)
      }
      continue
    }
    settling.delete(id)
    const prev = active.get(id)
    const text = it.delta && prev ? prev.text + it.text : it.text
    active.set(id, {
      conversationId: it.conversationId,
      authorId: it.authorId || prev?.authorId || "",
      turnId: it.turnId,
      key: it.key,
      parent: it.parent || prev?.parent || "",
      kind: it.kind || prev?.kind || LiveKind.UNSPECIFIED,
      text,
      startedAt: it.startedAt ?? prev?.startedAt,
    })
    dirty.add(it.turnId)
  }
  if (dirty.size > 0) notify(dirty)
}

/** Drops settling entries for a turn once durable steps have caught up to revision. */
export function settledTurn(turnId: string, knownRevision: bigint) {
  let changed = false
  for (const [id, entry] of settling) {
    if (entry.turnId === turnId && (entry.untilRevision ?? 0n) <= knownRevision) {
      settling.delete(id)
      changed = true
    }
  }
  if (changed) notify([turnId])
}

/** Resets all live state, for tests. */
export function resetLive() {
  const dirty = new Set<string>(turnListeners.keys())
  active.clear()
  settling.clear()
  revisions.clear()
  snapshots.clear()
  notify(dirty)
}

export function liveTurnSnapshot(turnId: string): readonly LiveEntry[] {
  let cached = snapshots.get(turnId)
  if (cached) return cached
  const list: LiveEntry[] = []
  for (const entry of active.values()) {
    if (entry.turnId === turnId) list.push(entry)
  }
  for (const entry of settling.values()) {
    if (entry.turnId === turnId) list.push(entry)
  }
  cached = list.length === 0 ? empty : list
  snapshots.set(turnId, cached)
  return cached
}

function subscribeTurn(turnId: string, listener: () => void) {
  let set = turnListeners.get(turnId)
  if (!set) turnListeners.set(turnId, (set = new Set()))
  set.add(listener)
  return () => {
    set.delete(listener)
    if (set.size === 0) turnListeners.delete(turnId)
  }
}

const noopSubscribe = () => () => {}

/** Live streaming entries for one coding turn. Re-renders only when that turn's live items change. */
export function useLiveTurn(turnId: string | undefined): readonly LiveEntry[] {
  return useSyncExternalStore(
    turnId ? (cb) => subscribeTurn(turnId, cb) : noopSubscribe,
    () => (turnId ? liveTurnSnapshot(turnId) : empty),
    () => empty,
  )
}

/** Live stdout/stderr text for a running command step, or empty when none is streaming. */
export function useLiveOutput(turnId: string | undefined, key: string): string {
  const items = useLiveTurn(key ? turnId : undefined)
  if (!key) return ""
  const found = items.find((it) => !it.settling && it.kind === LiveKind.OUTPUT && it.key === key)
  return found?.text ?? ""
}

/** Converts an ephemeral live THOUGHT/WORDS/REPLY entry into a CodingStep for rendering. */
export function asLiveStep(entry: LiveEntry): CodingStep {
  return create(CodingStepSchema, {
    id: 0n,
    key: entry.key,
    kind: entry.kind === LiveKind.THOUGHT ? StepKind.THOUGHT : StepKind.WORDS,
    state: entry.settling ? State.DONE : State.RUNNING,
    brief: false,
    text: entry.text,
    startedAt: entry.startedAt,
  })
}

/** Appends live THOUGHT/WORDS entries for one parent scope to durable steps without duplicates. */
export function withLiveSteps(
  durable: CodingStep[],
  live: readonly LiveEntry[],
  parent: string,
  knownRevision: bigint | undefined,
  roomRevision: bigint,
): CodingStep[] {
  const seen = new Set(durable.map((s) => s.key).filter(Boolean))
  const extra: CodingStep[] = []
  for (const entry of live) {
    if (entry.parent !== parent || !isStepKind(entry.kind)) continue
    if (seen.has(entry.key)) continue
    if (
      entry.settling &&
      knownRevision !== undefined &&
      knownRevision >= (entry.untilRevision ?? roomRevision)
    ) {
      continue
    }
    extra.push(asLiveStep(entry))
  }
  return extra.length === 0 ? durable : [...durable, ...extra]
}
