import { create } from "@bufbuild/protobuf"
import { expect, test } from "vitest"

import { AgentSchema } from "@rpc/letterati/v1/agents_pb"

import { begin, changed, follow, isPast } from "./self"

const agent = create(AgentSchema, {
  name: "Ferney",
  handle: "ferney",
  about: "Dry wit.",
  userName: "Kim",
  version: 1,
})
const wrote = (to: object, now = begin(agent)) => ({ ...now, to: { ...now.to, ...to } })

test("nothing has changed until some words are others", () => {
  expect(changed(begin(agent))).toBe(false)
  expect(changed(wrote({ name: "Ferney " }))).toBe(false)
  expect(changed(wrote({ userName: "" }))).toBe(true)
})

test("what the agent changes comes in where nobody writes", () => {
  const next = follow(wrote({ about: "Likes rain." }), { ...agent, name: "Voltaire", version: 2 })
  expect(next.to).toEqual({
    name: "Voltaire",
    handle: "ferney",
    about: "Likes rain.",
    userName: "Kim",
  })
  expect(next.from.version).toBe(2)
  expect(next.clash).toBe(false)
  expect(changed(next)).toBe(true)
})

test("where both write, one's own words stay and it is said", () => {
  let next = follow(wrote({ name: "Candide" }), { ...agent, name: "Voltaire", version: 2 })
  expect(next.to.name).toBe("Candide")
  expect(next.clash).toBe(true)
  next = follow(next, { ...agent, name: "Voltaire", about: "Kind.", version: 3 })
  expect(next.to.about).toBe("Kind.")
  expect(next.clash).toBe(true)
})

test("once one's own words are what the agent is, nothing is left to save", () => {
  const next = follow(wrote({ name: " Candide " }), { ...agent, name: "Candide", version: 2 })
  expect(changed(next)).toBe(false)
  expect(next.clash).toBe(false)
  expect(next.to.name).toBe("Candide")
})

test("a handle has no versions, and only the user changes it", () => {
  const next = { ...agent, handle: "volt" }
  expect(isPast(begin(agent), agent)).toBe(false)
  expect(isPast(begin(agent), next)).toBe(true)
  expect(follow(wrote({ name: "Candide" }), next).to).toMatchObject({
    name: "Candide",
    handle: "volt",
  })
  const both = follow(wrote({ handle: "candide" }), next)
  expect(both.to.handle).toBe("candide")
  expect(both.clash).toBe(false)
  expect(changed(both)).toBe(true)
})
