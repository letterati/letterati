import { create } from "@bufbuild/protobuf"
import { expect, test } from "vitest"

import { EventSchema } from "@rpc/letterati/v1/conversations_pb"

import { lines } from "./lines"
import { firstUnread, hasUnread, isShown } from "./unread"

const said = (id: number, agentId: string, text = "Hello.") =>
  create(EventSchema, {
    id: BigInt(id),
    agentId,
    body: { case: "message", value: { text } },
  })

test("only what others said is unread", () => {
  const all = lines(
    [
      said(1, "ferney"),
      said(2, ""),
      create(EventSchema, { id: 3n, agentId: "ferney", body: { case: "renamed", value: "Paint" } }),
      said(4, "ferney"),
      said(5, "codex"),
    ],
    [],
  )
  expect(firstUnread(all, 0)).toBeUndefined()
  expect([1, 2, 3].map((n) => firstUnread(all, n))).toEqual([5n, 4n, 1n])
  expect(hasUnread(all, 3)).toBe(true)
  // It is further back than the page has read.
  expect(hasUnread(all, 4)).toBe(false)
  expect(firstUnread(all, 4)).toBe(1n)
  expect(firstUnread([], 4)).toBeUndefined()
})

test("half of it is enough, and of what is long, half of the screen", () => {
  const screen = { top: 100, bottom: 500 }
  const at = (top: number, bottom: number) => isShown({ top, bottom }, screen)
  expect(at(200, 260)).toBe(true)
  expect(at(470, 530)).toBe(true)
  expect(at(471, 531)).toBe(false)
  expect(at(-1000, 299)).toBe(false)
  expect(at(-1000, 300)).toBe(true)
  expect(at(-1000, 2000)).toBe(true)
  expect(at(520, 560)).toBe(false)
  expect(at(100, 100)).toBe(false)
})
