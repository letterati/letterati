import { expect, test } from "vitest"

import { readWords, settle } from "./words"

const agents = [{ mainConversationId: "a" }, { mainConversationId: "b" }]

test("what is broken is read as far as it goes", () => {
  expect(readWords('{"a":"Hello","b":1}')).toEqual({ a: "Hello" })
  for (const kept of [null, "null", "Hello", "1"]) expect(readWords(kept)).toEqual({})
})

test("unsent words from before there were several are for the oldest agent", () => {
  expect(settle({}, agents, "Hello")).toEqual({ a: "Hello" })
  expect(settle({ a: "Later" }, agents, "Hello")).toEqual({ a: "Later" })
  // Nobody is there to have them yet.
  expect(settle({}, [], "Hello")).toEqual({})
})

test("words for an agent that is gone are forgotten", () => {
  const now = { a: "Hello", "a/files": "[]", b: "Well", "b/files": "[]" }
  expect(settle(now, agents)).toBe(now)
  expect(settle(now, agents.slice(1))).toEqual({ b: "Well", "b/files": "[]" })
})

test("words for a room stay, whichever agents there are", () => {
  const now = { "rooms/c": "All of you", "rooms/c/to": "a,b" }
  expect(settle(now, agents)).toBe(now)
})
