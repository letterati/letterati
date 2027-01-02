import { create, type MessageInitShape } from "@bufbuild/protobuf"
import { expect, test, vi } from "vitest"

import {
  GetWakeResponseSchema,
  ListWakesResponseSchema,
  type TimelineEntrySchema,
} from "@rpc/letterati/v1/timeline_pb"

vi.mock("./core", () => ({ listen: () => {}, transport: {} }))
const { add, byProgram, given, onward, partOf, partsOf } = await import("./timeline")

type Body = MessageInitShape<typeof TimelineEntrySchema>["body"]
const heard: Body = { case: "heard", value: {} }
const said: Body = { case: "said", value: {} }
const step = (...open: string[]): Body => ({
  case: "step",
  value: { open: open.map((id) => ({ id })) },
})
const call = (id: string, failed = false): Body => ({
  case: "call",
  value: { id, failed, result: { text: "ok" } },
})
const made = (within: string, n: number, failed = false): Body => ({
  case: "call",
  value: { id: `${within}:${n}`, within, failed },
})

const wake = (...entries: [id: number, body: Body][]) =>
  create(GetWakeResponseSchema, {
    wake: {},
    entries: entries.map(([id, body]) => ({ id: BigInt(id), body })),
  }) as Parameters<typeof onward>[0]

const page = (ids: number[], before = 0, after = 0) =>
  create(ListWakesResponseSchema, {
    wakes: ids.map((id) => ({ wake: { id: BigInt(id), steps: ids.length } })),
    before: BigInt(before),
    after: BigInt(after),
  })

test("the list of wakes has no gap and none twice", () => {
  const shown = (read: ReturnType<typeof add>) => [
    read.wakes.map((w) => Number(w.wake!.id)),
    Number(read.before),
    Number(read.after),
  ]
  const from = add(undefined, page([5, 4], 4, 5))
  expect(shown(from)).toEqual([[5, 4], 4, 5])
  const older = add(from, page([2, 1]), "older")
  expect(shown(older)).toEqual([[5, 4, 2, 1], 0, 5])
  const newer = add(older, page([8, 7]), "newer")
  expect(shown(newer)).toEqual([[8, 7, 5, 4, 2, 1], 0, 0])
  // The latest page tells of those anew that are in it.
  const later = add(newer, page([9, 8, 7], 7))
  expect(shown(later)).toEqual([[9, 8, 7, 5, 4, 2, 1], 0, 0])
  expect(later.wakes[1]!.wake!.steps).toBe(3)
  // More came meanwhile than it has.
  expect(shown(add(later, page([30, 29], 29)))).toEqual([[30, 29], 29, 0])
})

test("a wake is taken apart into what was heard and the steps", () => {
  const { entries } = wake(
    [1, heard],
    [2, step()],
    [3, call("a", true)],
    [4, heard],
    [5, said],
    [6, step("p")],
    [7, made("p", 1, true)],
    [8, step()],
  )
  const parts = partsOf(entries)
  expect(parts.map((p) => [p.id, ...p.did.map((e) => e.id)].map(Number))).toEqual([
    [1],
    [2, 3, 5],
    [4],
    [6],
    [8],
  ])
  expect(parts.filter((p) => p.troubled).map((p) => Number(p.id))).toEqual([2, 6])
  // A link may name any entry.
  expect([1n, 5n, 4n, 7n].map((id) => Number(partOf(parts, id)!.id))).toEqual([1, 2, 4, 6])
})

test("a step with calls that are not done is read again", () => {
  expect(onward(wake([1, heard], [2, step("a", "b")], [3, call("a")]))).toBe(1n)
  expect(onward(wake([1, heard], [2, step("a")], [3, call("a")]))).toBe(3n)
  // Some providers count anew in each step.
  expect(onward(wake([2, step("a")], [3, call("a")], [4, step("a")]))).toBe(3n)
  expect(onward(wake())).toBe(0n)
})

test("what a program called is told with the call that ran it", () => {
  const all = wake(
    [1, made("not read", 1)],
    [2, step("a")],
    [3, made("a", 1)],
    [4, made("a", 2)],
    [5, call("a")],
    [6, step("a")], // some providers count anew in each step
    [7, made("a", 1)],
    [8, step("b")],
    [9, made("b", 1)],
    [10, call("b")],
    [11, made("b", 2)], // in the background
  ).entries
  expect(
    [...byProgram(all)].map(([ran, calls]) => [
      all.findIndex(({ body }) =>
        body.case === "step" ? body.value.open.includes(ran) : body.value === ran,
      ),
      calls.map((e) => Number(e.id)),
    ]),
  ).toEqual([
    [4, [3, 4]],
    [5, [7]],
    [9, [9, 11]],
  ])
})

test("what a call was given stands in one line", () => {
  const { entries } = wake([
    1,
    {
      case: "call",
      value: {
        arguments: [
          { name: "a", value: { text: " one\n  two " } },
          { name: "b", value: { text: "" } },
          { name: "c", value: { text: "3" } },
        ],
      },
    },
  ])
  const { body } = entries[0]!
  expect(body.case === "call" && given(body.value)).toBe("one two · 3")
})
