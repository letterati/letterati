import { create } from "@bufbuild/protobuf"
import { timestampFromMs } from "@bufbuild/protobuf/wkt"
import { expect, test } from "vitest"

import {
  type Event,
  EventSchema,
  Origin_By,
  OriginSchema,
} from "@rpc/letterati/v1/conversations_pb"

import { forwarded, joined, lines, readOutbox, type Sent, viaOf } from "./lines"

const said = (id: number, text: string, agentId = "", to: string[] = []) =>
  create(EventSchema, {
    id: BigInt(id),
    agentId,
    sentId: agentId ? "" : `sent-${id}`,
    body: { case: "message", value: { text, to } },
  })
const sent = (id: number, text: string, via: string) =>
  create(EventSchema, {
    id: BigInt(id),
    agentId: "f",
    body: { case: "message", value: { text, via } },
  })
const happened = (id: number, agentId: string, body: Event["body"]) =>
  create(EventSchema, { id: BigInt(id), agentId, body } as Event)
const waiting: Sent = {
  id: "x",
  conversationId: "c",
  text: "And?",
  files: [],
  to: [],
  toAll: false,
  at: 5,
  failed: false,
}
const picture = { id: "p", name: "p", type: "image/png", size: 9, width: 3, height: 2, small: true }

test("an agent’s words in a row belong together, and the user’s stand alone", () => {
  const all = lines(
    [
      // Without a word there is nothing to show.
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

test("only what was said within five minutes shares one time", () => {
  const minutes = [0, 3, 5, 6, 240].map((minute, i) =>
    create(EventSchema, { ...said(i + 1, "Well.", "f"), at: timestampFromMs(minute * 60_000) }),
  )
  expect(lines(minutes, []).map((l) => [l.follows, l.last])).toEqual([
    [false, false],
    [true, false],
    [true, true],
    [false, true],
    [false, true],
  ])
})

const by = (id: number, value: object) =>
  create(EventSchema, { id: BigInt(id), agentId: "f", body: { case: "message", value } } as Event)

test("whispers are apart from what everybody hears, and what is not here is named", () => {
  const all = lines(
    [
      by(1, { text: "Hello.", via: "Telegram" }),
      by(2, { text: "Who is that?", whisper: true }),
      by(3, { text: "", named: [{ name: "plan.pdf" }, { name: "", voice: true }] }),
      by(4, { text: "", unshown: true }),
    ],
    [],
  )
  expect(all.map((l) => [l.text, l.whisper, l.follows, l.lacks.length])).toEqual([
    ["Hello.", false, false, 0],
    ["Who is that?", true, false, 0],
    ["", false, false, 2],
    ["", false, true, 1],
  ])
})

test("in a room each speaker begins anew, and so do words for somebody else", () => {
  const all = lines(
    [
      said(1, "Shall we?", "", ["v"]),
      said(2, "Yes.", "f"),
      said(3, "No.", "v"),
      said(4, "Why not?", "v"),
      said(5, "Tell me.", "v", ["f"]),
      said(5, "Now.", "v", ["f"]),
      said(5, "Well.", "v"),
      happened(6, "", { case: "joined", value: "m" }),
      said(7, "I will.", "f"),
      happened(8, "", { case: "removed", value: "f" }),
      said(9, "Gone.", "f"),
    ],
    [{ ...waiting, to: ["v"] }],
  )
  expect(all.map((l) => [l.text, l.by, l.to, l.follows, l.last])).toEqual([
    ["Shall we?", "", ["v"], false, true],
    ["Yes.", "f", [], false, true],
    ["No.", "v", [], false, false],
    ["Why not?", "v", [], true, true],
    ["Tell me.", "v", ["f"], false, false],
    ["Now.", "v", ["f"], true, true],
    ["Well.", "v", [], false, true],
    [undefined, "", [], false, true],
    ["I will.", "f", [], false, true],
    [undefined, "", [], false, true],
    ["Gone.", "f", [], false, true],
    ["And?", "", ["v"], false, true],
  ])
})

test("files alone are something said", () => {
  const arrived = create(EventSchema, {
    id: 1n,
    body: { case: "message", value: { files: [{ ...picture, size: 9n }] } },
  })
  const all = lines([arrived], [{ ...waiting, text: "", files: [picture] }])
  expect(all.map((l) => [l.text, l.files])).toEqual([
    ["", [picture]],
    ["", [picture]],
  ])
})

test("words that went to a messaging platform begin anew, so that it stands beside them", () => {
  const all = lines(
    [sent(1, "One.", "Telegram"), sent(2, "Two.", "Telegram"), sent(3, "Three.", "")],
    [],
  )
  expect(all.map((l) => [viaOf(l), l.follows, l.last])).toEqual([
    ["Telegram", false, false],
    ["Telegram", true, true],
    ["", false, true],
  ])
})

test("what an earlier page sent counts as failed", () => {
  const old = { id: "x", conversationId: "c", text: "And?", at: 5, failed: false }
  const kept = { ...old, to: ["v", 3], toAll: true, files: [picture, { id: "q" }] }
  expect(readOutbox(JSON.stringify([old, kept, { id: 3 }, null]))).toEqual([
    { ...old, to: [], toAll: false, files: [], failed: true },
    { ...old, to: ["v"], toAll: true, files: [picture], failed: true },
  ])
  const reply = { event: "12", by: 1, who: "", text: "Blue.", files: [] }
  expect(readOutbox(JSON.stringify([{ ...old, reply }]))[0]).toMatchObject({ reply })
  for (const bad of [null, "", "{", "{}", "null"]) expect(readOutbox(bad)).toEqual([])
})

test("what a turn ended with stands under the turn, and nothing goes on from it", () => {
  const over = create(EventSchema, {
    id: 2n,
    agentId: "codex",
    body: { case: "message", value: { text: "Done.", turnId: "t" } },
  })
  const all = lines(
    [said(1, "One thing first.", "codex"), over, said(3, "And another.", "codex")],
    [],
  )
  expect(all.map((l) => l.follows)).toEqual([false, false, false])
})

test("what the core answered with before its stream told of it is there once", () => {
  const have = [said(1, "Hello."), said(2, "I am Ferney.", "f")]
  const told = [...have, said(3, "Well then.")]
  expect(joined(have, told)).toEqual(told)
  expect(joined([], told)).toEqual(told)
})

const from = (origin: object) => forwarded(create(OriginSchema, origin), "Ferney")

test("a forwarded message says where it was first, as far as anybody knows", () => {
  expect(from({ by: Origin_By.USER, name: "Kim" })).toBe("Forwarded from you")
  expect(from({ by: Origin_By.AGENT, name: "ferney_bot" })).toBe("Forwarded from Ferney")
  expect(from({ name: "Mira" })).toBe("Forwarded from Mira")
  expect(from({ name: "News", signature: "Lee" })).toBe("Forwarded from News (Lee)")
  expect(from({})).toBe("Forwarded")
})

const at = (minute: number) => timestampFromMs(minute * 60_000)
const asks = (id: number, settled?: number) =>
  create(EventSchema, {
    id: BigInt(id),
    agentId: "f",
    at: at(id),
    body: { case: "secret", value: { id: "s", settledAt: settled ? at(settled) : undefined } },
  })
/** In which order some events stand. */
const order = (events: Event[]) =>
  lines(
    events.map((e) => ({ ...e, at: at(Number(e.id)) })),
    [],
  ).map((l) => `${l.event!.id}${l.follows ? " follows" : ""}`)

test("what an agent asks the user to enter stands below its words about that, and no others", () => {
  // Most models ask first, and then say what it is for.
  expect(order([said(1, "Publish it."), asks(2), said(3, "I need it.", "f")])).toEqual([
    "1",
    "3",
    "2",
  ])
  expect(
    order([
      said(1, "One.", "f"),
      asks(2),
      said(3, "Two.", "f"),
      said(4, "No."),
      said(5, "Well.", "f"),
    ]),
  ).toEqual(["1", "3 follows", "2", "4", "5"])
  expect(order([asks(1, 3), said(2, "I need it.", "f"), said(4, "It is published.", "f")])).toEqual(
    ["2", "1", "4"],
  )
})
