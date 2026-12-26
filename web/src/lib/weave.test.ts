import { create } from "@bufbuild/protobuf"
import { expect, test } from "vitest"

import { CodingState as State, CodingTurnSchema } from "@rpc/letterati/v1/coding_agents_pb"
import { EventSchema } from "@rpc/letterati/v1/conversations_pb"

import { lines, type Sent } from "./lines"
import { behind, join, put, type Turns, weave } from "./weave"

const turn = (id: string, after: number, state = State.DONE) =>
  create(CodingTurnSchema, { id, afterEvent: BigInt(after), state })
const running = create(CodingTurnSchema, { id: "now", state: State.RUNNING })

/** Words of the user, or those a turn ended with. */
const said = (id: number, turnId = "") =>
  create(EventSchema, {
    id: BigInt(id),
    agentId: turnId && "codex",
    sentId: turnId ? "" : `sent-${id}`,
    body: { case: "message", value: { text: String(id), turnId } },
  })
const waiting: Sent = {
  id: "x",
  conversationId: "c",
  text: "new",
  files: [],
  to: [],
  toAll: false,
  at: 5,
  failed: false,
}

const shown = (events: ReturnType<typeof said>[], known: Turns, more = false, sent: Sent[] = []) =>
  weave(lines(events, sent), more, known).map((r) =>
    r.turn ? r.turn.id : r.line.event ? Number(r.line.event.id) : "sent",
  )

test("a turn stands between what it was told and what it said", () => {
  const turns = [turn("a", 1), turn("b", 3)]
  expect(shown([said(1), said(2, "a"), said(3), said(4, "b")], { turns, more: false })).toEqual([
    1,
    "a",
    2,
    3,
    "b",
    4,
  ])
})

test("one that ended without words stands behind what was said to it", () => {
  const turns = [turn("a", 2, State.STOPPED)]
  expect(shown([said(1), said(2), said(3)], { turns, more: false })).toEqual([1, 2, "a", 3])
  expect(shown([said(1), said(2)], { turns, more: false }, false, [waiting])).toEqual([
    1,
    2,
    "a",
    "sent",
  ])
})

test("the one that runs is at the end, whatever was said meanwhile", () => {
  const turns = [turn("a", 1), running]
  const all = [said(1), said(2, "a"), said(3), said(4)]
  expect(shown(all, { turns, more: false })).toEqual([1, "a", 2, 3, 4, "now"])
})

test("one whose words came before the news of its end stands before them", () => {
  expect(shown([said(1), said(2, "now")], { turns: [running], more: false })).toEqual([1, "now", 2])
})

test("what is older of one of the two waits for the other", () => {
  // Turns of words that are not on the page yet.
  const turns = [turn("a", 1), turn("b", 5), turn("c", 7)]
  expect(shown([said(6, "b"), said(7), said(8, "c")], { turns, more: false }, true)).toEqual([
    "b",
    6,
    7,
    "c",
    8,
  ])
  // Words of turns that are not on the page yet.
  const late = { turns: [turn("c", 7)], more: true }
  expect(shown([said(5), said(6, "b"), said(7), said(8, "c")], late)).toEqual(["c", 8])
  expect(behind(5n, late)).toBe(true)
  expect(behind(5n, { ...late, more: false })).toBe(false)
  expect(behind(8n, late)).toBe(false)
  expect(behind(undefined, late)).toBe(false)
})

test("a turn takes its own place, and a new one the last", () => {
  const have = { turns: [turn("a", 1), running], more: true }
  const over = turn("now", 3)
  expect(put(have, over)).toEqual({ turns: [have.turns[0], over], more: true })
  expect(put({ turns: [over], more: false }, running).turns).toHaveLength(1)
  expect(put({ turns: [have.turns[0]!], more: false }, running).turns.at(-1)).toBe(running)
})

test("the latest go behind those that are known", () => {
  const [a, b, c, d] = [1, 2, 3, 4].map((n) => turn(String(n), n))
  const have = { turns: [a!, b!, c!], more: false }
  expect(join(have, { turns: [c!, d!], more: true })).toEqual({ turns: [a, b, c, d], more: false })
  // There may be some between them.
  expect(join(have, { turns: [d!], more: true })).toEqual({ turns: [d], more: true })
  expect(join(undefined, { turns: [], more: false })).toEqual({ turns: [], more: false })
})
