import { expect, test } from "vitest"

import { begins, By, readReply, replyOf } from "./reply"

test("a reply that was kept is read, and anything else is none", () => {
  const reply = { event: "12", by: By.MEMBER, who: "a", text: "Blue.", files: ["b.png"] }
  expect(readReply(JSON.stringify(reply))).toEqual(reply)
  const from = { by: 0, name: "Lee", signature: "" }
  expect(replyOf({ ...reply, files: [1, "c"], from })).toEqual({ ...reply, files: ["c"], from })
  // Only what is in the conversation can be replied to.
  for (const event of ["", "x", 12]) expect(replyOf({ ...reply, event })).toBeUndefined()
  for (const kept of ["", "null", "{", '{"event":"1"}']) expect(readReply(kept)).toBeUndefined()
})

test("what is long is only begun", () => {
  expect(begins(" One\n\ntwo ")).toBe("One two")
  expect(begins("字".repeat(201))).toBe(`${"字".repeat(200)}…`)
})
