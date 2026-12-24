import { expect, test } from "vitest"

import { choose } from "./choosing"

const programs = ["codex", "claude"]
const press = (id: string, ...chosen: string[]) => choose(id, chosen, programs)

test("agents come in any number, and go again", () => {
  expect(press("ada")).toEqual(["ada"])
  expect(press("cleo", "ada", "bea")).toEqual(["ada", "bea", "cleo"])
  expect(press("ada", "ada", "bea")).toEqual(["bea"])
})

test("a coding agent comes alone or with one agent, whoever was first", () => {
  expect(press("codex")).toEqual(["codex"])
  expect(press("codex", "ada")).toEqual(["ada", "codex"])
  expect(press("ada", "codex")).toEqual(["codex", "ada"])
})

test("of two coding agents the one pressed last stays, and the agent with it", () => {
  expect(press("claude", "codex")).toEqual(["claude"])
  expect(press("claude", "ada", "codex")).toEqual(["ada", "claude"])
})

test("a second agent and a coding agent keep each other out", () => {
  expect(press("bea", "ada", "codex")).toBeUndefined()
  expect(press("codex", "ada", "bea")).toBeUndefined()
  // Once one has gone, the other can come.
  expect(press("codex", ...press("ada", "ada", "bea")!)).toEqual(["bea", "codex"])
  expect(press("bea", ...press("codex", "ada", "codex")!)).toEqual(["ada", "bea"])
})
