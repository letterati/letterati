import { create } from "@bufbuild/protobuf"
import { renderToStaticMarkup as html } from "react-dom/server"
import { expect, test, vi } from "vitest"

import { RoomSchema } from "@rpc/letterati/v1/rooms_pb"

let phone = false
vi.mock("@/lib/look", () => ({ usePhone: () => phone }))
vi.stubGlobal("matchMedia", () => ({ matches: false }))
const { Present } = await import("./present")

const people = ["Ferney", "Codex", "Voltaire", "Rousseau", "Diderot", "Sophie"].map((name) => ({
  id: name[0]!,
  name,
  hue: 20,
  away: name === "Voltaire",
}))
const room = create(RoomSchema, {
  members: [{ agentId: "R", workingSince: {} }],
  codingAgent: { id: "C" },
  unseen: { F: 3, C: 120, V: 2, R: 4 },
})
/** The header of a room: what each portrait says of itself, and shows. */
function head(there = people, near = ["F", "C", "R", "D", "S"]) {
  const page = html(<Present room={room} people={there} nudge={{ near, nudge: async () => {} }} />)
  return [...page.matchAll(/<button[^>]*aria-label="([^"]*)".*?<\/button>/g)].map(
    ([button, name]) => [name, /tabular-nums[^>]*>([^<]+)<\/span>/.exec(button)?.[1]],
  )
}

test("each portrait tells how its member stands", () => {
  expect(head(people.slice(0, 5))).toEqual([
    ["Ferney, 3 unread. Nudge", "3"],
    ["Codex, 120 unread. Nudge", "99+"],
    // Paused, one sees nothing and cannot be nudged.
    ["Voltaire, Paused", undefined],
    // At work, it reads what there is by itself.
    ["Rousseau, Working. Nudge", undefined],
    ["Diderot, Up to date. Nudge", undefined],
  ])
})

test("without its Space a coding agent is not paused, but at an end", () => {
  const gone = people.slice(0, 2).map((who) => ({ ...who, away: who.id === "C" }))
  expect(head(gone, ["F"])[1]).toEqual(["Codex, Its Space is deleted", undefined])
})

test("one alone needs no portrait", () => {
  expect(head(people.slice(0, 1))).toEqual([])
})

test("those there is no place for are behind the last one", () => {
  expect(head().map(([name]) => name)).toEqual([
    "Ferney, 3 unread. Nudge",
    "Codex, 120 unread. Nudge",
    "Voltaire, Paused",
    "Rousseau, Working. Nudge",
    "2 more members",
  ])
  phone = true
  expect(head().map(([name]) => name)).toEqual([
    "Ferney, 3 unread. Nudge",
    "Codex, 120 unread. Nudge",
    "4 more members",
  ])
  expect(head(people.slice(0, 3))).toHaveLength(3)
  phone = false
})
