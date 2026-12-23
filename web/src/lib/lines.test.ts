import { create } from "@bufbuild/protobuf"
import { expect, test } from "vitest"

import { EventSchema } from "@rpc/letterati/v1/conversations_pb"

import { lines, readOutbox, type Sent } from "./lines"

const said = (id: number, text: string, agentId = "") =>
  create(EventSchema, {
    id: BigInt(id),
    agentId,
    sentId: agentId ? "" : `sent-${id}`,
    body: { case: "message", value: { text } },
  })

test("an agent’s words in a row belong together, and the user’s stand alone", () => {
  const waiting: Sent = { id: "x", conversationId: "c", text: "And?", at: 5, failed: false }
  const all = lines(
    [
      // Woken without a word: there is nothing to show of the letter.
      create(EventSchema, { id: 1n, body: { case: "letter", value: { to: "Ferney" } } }),
      said(2, "Hello.", "f"),
      said(3, "Good morning.", "f"),
      said(4, "Morning."),
      said(5, "Slept well?"),
      said(6, "I do not sleep.", "f"),
    ],
    [waiting],
  )
  expect(all.map((l) => [l.text, l.own, l.follows, l.last])).toEqual([
    ["Hello.", false, false, false],
    ["Good morning.", false, true, true],
    ["Morning.", true, false, true],
    ["Slept well?", true, false, true],
    ["I do not sleep.", false, false, true],
    ["And?", true, false, true],
  ])
  expect(all[2]!.key).toBe("sent-4")
})

test("what an earlier page sent counts as failed", () => {
  const kept = { id: "x", conversationId: "c", text: "And?", at: 5, failed: false }
  expect(readOutbox(JSON.stringify([kept, { id: 3 }, null]))).toEqual([{ ...kept, failed: true }])
  for (const bad of [null, "", "{", "{}", "null"]) expect(readOutbox(bad)).toEqual([])
})
