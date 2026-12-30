import { create } from "@bufbuild/protobuf"
import { beforeEach, expect, test } from "vitest"

import {
  CodingState as State,
  CodingStep_Kind as StepKind,
  CodingStepSchema,
} from "@rpc/letterati/v1/coding_agents_pb"
import { RoomSchema } from "@rpc/letterati/v1/rooms_pb"
import { LiveItem_Kind as LiveKind, LiveItemSchema } from "@rpc/letterati/v1/system_pb"

import { hearLive, liveTurnSnapshot, resetLive, settledTurn, withLiveSteps } from "./live"

beforeEach(() => resetLive())

const item = (init: Parameters<typeof create<typeof LiveItemSchema>>[1]) =>
  create(LiveItemSchema, { conversationId: "r1", authorId: "a1", turnId: "t1", ...init })

const room = (revision: bigint) =>
  create(RoomSchema, { id: "r1", codingAgent: { id: "a1", revision } })

test("applies incremental deltas, replaces on full snapshot, and settles without flicker", () => {
  hearLive([item({ key: "k1", kind: LiveKind.THOUGHT, text: "**One**\nHello" })], true)
  hearLive([item({ key: "k1", kind: LiveKind.THOUGHT, text: " world", delta: true })], true)
  expect(liveTurnSnapshot("t1")[0]?.text).toBe("**One**\nHello world")

  let merged = withLiveSteps([], liveTurnSnapshot("t1"), "", 1n, 1n)
  expect(merged).toHaveLength(1)
  expect(merged[0]!.state).toBe(State.RUNNING)
  expect(merged[0]!.brief).toBe(false)
  expect(merged[0]!.text).toBe("**One**\nHello world")

  // Full snapshot replaces text cleanly, then delta appends on top.
  hearLive([item({ key: "k1", kind: LiveKind.THOUGHT, text: "**One**\nHello world" })], false, [
    room(2n),
  ])
  hearLive([item({ key: "k1", kind: LiveKind.THOUGHT, text: "!", delta: true })], true)
  expect(liveTurnSnapshot("t1")[0]?.text).toBe("**One**\nHello world!")

  // Full snapshot drops active item when durable step commits at revision 3.
  hearLive([], false, [room(3n)])

  // While ListSteps is still at revision 2, settling entry stays visible (no flicker).
  merged = withLiveSteps([], liveTurnSnapshot("t1"), "", 2n, 3n)
  expect(merged).toHaveLength(1)
  expect(merged[0]!.state).toBe(State.DONE)
  expect(merged[0]!.key).toBe("k1")

  // Once ListSteps returns durable step at revision 3 with the same key, it deduplicates.
  const durable = [
    create(CodingStepSchema, { id: 10n, key: "k1", kind: StepKind.THOUGHT, state: State.DONE }),
  ]
  merged = withLiveSteps(durable, liveTurnSnapshot("t1"), "", 3n, 3n)
  expect(merged).toHaveLength(1)
  expect(merged[0]!.id).toBe(10n)

  // Calling settledTurn garbage-collects settling entries at revision <= 3.
  settledTurn("t1", 3n)
  expect(liveTurnSnapshot("t1")).toHaveLength(0)
})
