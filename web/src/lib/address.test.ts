import { expect, test } from "vitest"

import { addressOf, agentAt } from "./address"

test("an agent is at its id, at its handle, and where it was while the page is open", () => {
  const ada = { id: "0a", handle: "ada" }
  const bea = { id: "0b", handle: "" }
  expect([ada, bea].map(addressOf)).toEqual(["ada", "0b"])
  expect(agentAt([ada, bea], "Ada")).toBe(ada)
  expect(agentAt([ada, bea], "0a")).toBe(ada)
  expect(agentAt([ada, bea], "0b")).toBe(bea)
  expect(agentAt([ada, bea], "eve")).toBeUndefined()

  const eve = { id: "0a", handle: "eve" }
  expect(agentAt([eve, bea], "Ada")).toBe(eve)
  // Somebody else has it now.
  const other = { id: "0b", handle: "ada" }
  expect(agentAt([eve, other], "Ada")).toBe(other)
  // One that nobody has opened is not known.
  expect(agentAt([bea], "ada")).toBeUndefined()
})
