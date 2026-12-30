import { create, type MessageInitShape } from "@bufbuild/protobuf"
import { expect, test, vi } from "vitest"

import {
  ListTimelineResponseSchema,
  type TimelineEntrySchema,
  WakeState,
} from "@rpc/letterati/v1/timeline_pb"

import type { Read, Side } from "./timeline"

vi.mock("./core", () => ({ listen: () => {}, transport: {} }))
const { add, byProgram, byWake, given, onward } = await import("./timeline")

type Body = MessageInitShape<typeof TimelineEntrySchema>["body"]
const heard: Body = { case: "heard", value: {} }
const step = (...open: string[]): Body => ({
  case: "step",
  value: { open: open.map((id) => ({ id })) },
})
const call = (id: string): Body => ({ case: "call", value: { id, result: { text: "ok" } } })
const made = (within: string, n: number): Body => ({
  case: "call",
  value: { id: `${within}:${n}`, within },
})

/** An answer: entries by their id and the wake they are of, and how many steps
 * each of the wakes has. */
const answer = (
  entries: [id: number, wake: number, body: Body][],
  wakes: [id: number, steps: number, state?: WakeState][],
  more: { older?: boolean; newer?: boolean } = {},
) =>
  create(ListTimelineResponseSchema, {
    entries: entries.map(([id, wake, body]) => ({ id: BigInt(id), wake: BigInt(wake), body })),
    wakes: wakes.map(([id, steps, state = WakeState.OVER]) => ({ id: BigInt(id), steps, state })),
    ...more,
  })

const read = (...answers: [ReturnType<typeof answer>, Side][]) =>
  answers.reduce<Read | undefined>((had, [res, side]) => add(had, res, side), undefined)!

const told = (of: Read, filtered = false) =>
  byWake(of, filtered).map(({ wake, entries, before, after }) =>
    [before ? "…" : "", `${wake.id}:`, ...entries.map((e) => String(e.id)), after ? "…" : ""]
      .filter(Boolean)
      .join(" "),
  )

test("wakes that went on side by side are told apart, the latest first", () => {
  const all = read([
    answer(
      [
        [6, 2, step()],
        [5, 1, step()],
        [4, 2, heard],
        [3, 1, step("a")],
        [2, 2, heard],
        [1, 1, heard],
      ],
      [
        [2, 1],
        [1, 2],
      ],
    ),
    "older",
  ])
  expect(told(all)).toEqual(["2: 2 4 6", "1: 1 3 5"])
})

test("what a program called is told with the call that ran it", () => {
  const all = answer(
    [
      [1, 1, made("not read", 1)],
      [2, 1, step("a")],
      [3, 1, made("a", 1)],
      [4, 1, made("a", 2)],
      [5, 1, call("a")],
      [6, 1, step("a")], // some providers count anew in each step
      [7, 1, made("a", 1)],
    ],
    [[1, 2]],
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
  ])
})

test("a wake of which only a part was read says so", () => {
  const middle = answer(
    [
      [12, 11, step("a")],
      [11, 11, heard],
      [10, 4, step()],
    ],
    [
      [11, 3],
      [4, 5],
    ],
    { older: true, newer: true },
  )
  expect(told(read([middle, "older"]))).toEqual(["11: 11 12 …", "… 4: 10"])
  // With a filter there is always something that is not shown.
  expect(told(read([middle, "older"]), true)).toEqual(["11: 11 12", "4: 10"])

  const older = answer([[4, 4, heard]], [[4, 5]], { newer: true })
  const newer = answer([[13, 11, call("a")]], [[11, 3]], { older: true })
  const both = read([middle, "older"], [older, "older"], [newer, "newer"])
  expect([both.older, both.newer]).toEqual([false, false])
  expect(told(both)).toEqual(["11: 11 12 13", "4: 4 10"])
})

test("what was not over is asked about again", () => {
  const over = read([answer([[1, 1, step("a")]], [[1, 1]]), "older"])
  expect(onward(over)).toEqual({ after: 1n, wakes: [] })

  const going = answer(
    [
      [9, 8, heard],
      [8, 8, heard],
      [7, 3, call("a")],
      [6, 3, step("a", "b")],
      [3, 3, heard],
    ],
    [
      [8, 0, WakeState.WAITING],
      [3, 1, WakeState.GOING],
    ],
  )
  // The step is read once more, since one of its calls may be done now.
  expect(onward(read([going, "older"]))).toEqual({ after: 5n, wakes: [8n, 3n] })
  const done = answer(
    [
      [11, 3, step()],
      [10, 3, call("b")],
      [6, 3, step()],
    ],
    [[3, 2]],
  )
  expect(onward(read([going, "older"], [done, "newer"]))).toEqual({ after: 11n, wakes: [8n] })
  expect(onward({ entries: [], wakes: new Map(), older: false, newer: false, rooms: [] })).toEqual({
    after: 0n,
    wakes: [],
  })
})

test("what a call was given stands in one line", () => {
  const res = answer(
    [
      [
        1,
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
      ],
    ],
    [[1, 1]],
  )
  const { body } = res.entries[0]!
  expect(body.case === "call" && given(body.value)).toBe("one two · 3")
})
