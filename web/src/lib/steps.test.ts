import { create, type MessageInitShape } from "@bufbuild/protobuf"
import { timestampFromMs } from "@bufbuild/protobuf/wkt"
import { expect, test } from "vitest"

import {
  CodingFile_Kind as Change,
  CodingPlanItem_State as Item,
  CodingRequest_State as Asked,
  CodingState as State,
  CodingStep_Kind as Kind,
  CodingStepSchema,
} from "@rpc/letterati/v1/coding_agents_pb"

import {
  byParent,
  current,
  editsOf,
  final,
  type Heard,
  outcome,
  outermost,
  parts,
  runs,
  took,
  words,
} from "./steps"

const step = (init: MessageInitShape<typeof CodingStepSchema>) =>
  create(CodingStepSchema, { state: State.DONE, ...init })
const line = (init: MessageInitShape<typeof CodingStepSchema>, heard?: Heard) => {
  const { say, what = "" } = words(step(init), "/srv/site", heard)
  return say({ what })
}
const { COMMAND, EDIT, LOOK, WEB, TOOL, AGENT, PLAN, HEARD, ASKED, WORDS, THOUGHT } = Kind

test("a step is one line, now or in the past", () => {
  const command = "\u001b[1mgo test ./...\n| tail"
  expect(line({ kind: COMMAND, command })).toBe("Ran go test ./...")
  expect(line({ kind: COMMAND, command, state: State.RUNNING })).toBe("Running go test ./...")
  expect(line({ kind: LOOK, name: "Read", detail: "a/b.go" })).toBe("Read a/b.go")
  expect(line({ kind: LOOK, name: "Read", detail: "/srv/site/a/b.go" })).toBe("Read a/b.go")
  expect(line({ kind: LOOK, name: "Grep", detail: "main  /srv/site/a" })).toMatch(/main {2}a$/)
  // One nobody has thought of yet.
  expect(line({ kind: LOOK, name: "Peek", detail: "main" })).toBe("Used Peek main")
  expect(line({ kind: WEB, detail: "https://example.org/a" })).toBe("Read https://example.org/a")
  expect(line({ kind: TOOL, name: "mail.send" })).toBe("Used mail.send")
  expect(line({ kind: AGENT, text: "Look for it.\nAll of it." })).toContain("Look for it.")
  expect(line({ kind: WORDS, text: "## Now **the** `tests`\nand" })).toBe("Now the tests")
  expect(line({ kind: THOUGHT, text: "1. First" })).toBe("Thought: First")
  expect(
    line({
      kind: THOUGHT,
      state: State.RUNNING,
      text: "**First part**\n\nChecking...\n\n**Second part**\n\nPlanning...",
    }),
  ).toBe("Thought: Second part")
  expect(
    line({
      kind: THOUGHT,
      state: State.DONE,
      text: "**First part**\n\nChecking...\n\n**Second part**\n\nPlanning...",
    }),
  ).toBe("Thought: First part")
  expect(line({ kind: HEARD }, { text: "And the docs\ntoo" })).toBe("You said: And the docs")
  expect(line({ kind: HEARD }, { text: "Go on", by: "Ferney" })).toBe("Ferney said: Go on")
  expect(line({ kind: HEARD })).not.toBe("")
})

test("what it does in the room is told without the name of a tool", () => {
  const did = ["room_say", "room_history"].flatMap((name) => [
    line({ kind: TOOL, name }),
    line({ kind: TOOL, name, state: State.RUNNING }),
  ])
  expect(new Set(did).size).toBe(4)
  for (const said of did) expect(said).not.toMatch(/_|[Uu]s(ed|ing)/)
  // Neither is a name of its own that means something to the language.
  expect(line({ kind: TOOL, name: "constructor" })).toBe("Used constructor")
})

const file = (path: string, kind = Change.CHANGE) => ({ path, kind })

test("a change names its file, or says how many", () => {
  expect(line({ kind: EDIT, files: [file("a/b.go")] })).toBe("Changed b.go")
  expect(line({ kind: EDIT, files: [file("a/b.go", Change.CREATE)] })).toBe("Created b.go")
  expect(line({ kind: EDIT, files: [file("a/b.go", Change.DELETE)] })).toBe("Deleted b.go")
  expect(line({ kind: EDIT, files: [file("a"), file("b")] })).toBe("Changed 2 files")
})

test("a plan says how far it is, and a request how it was answered", () => {
  const plan = [Item.DONE, Item.DOING, Item.OPEN].map((state) => ({ text: "x", state }))
  expect(line({ kind: PLAN, plan })).toMatch(/1\D+3/)
  const request = { kind: COMMAND, command: "git push" }
  const said = Object.values(Asked)
    .filter((state) => typeof state === "number")
    .map((state) => line({ kind: ASKED, request: { ...request, state } }))
  expect(said.every((s) => s.includes("git push"))).toBe(true)
  // The first two are both still open.
  expect(new Set(said).size).toBe(said.length - 1)
})

test("only what did not go well says so", () => {
  expect(outcome(step({ kind: COMMAND }))).toBeUndefined()
  expect(outcome(step({ kind: COMMAND, state: State.RUNNING }))).toBeUndefined()
  expect(outcome(step({ kind: COMMAND, exitCode: 2, state: State.FAILED }))).toContain("2")
  expect(outcome(step({ kind: TOOL, state: State.FAILED }))).toBeTruthy()
  expect(outcome(step({ kind: COMMAND, exitCode: 137, state: State.STOPPED }))).not.toContain("137")
  expect(outcome(step({ kind: TOOL, state: State.UNANSWERED }))).toBeTruthy()
})

test("the clocks of two machines never make less than nothing", () => {
  const at = timestampFromMs
  expect(took({ startedAt: at(1000), endedAt: at(4400) })).toBe(3)
  expect(took({ startedAt: at(4000), endedAt: at(1000) })).toBe(0)
  expect(took({ startedAt: at(4000) })).toBeUndefined()
})

test("many of one kind make one line, once they are over", () => {
  let id = 0n
  const some = (kind: Kind, count: number, state = State.DONE) =>
    Array.from({ length: count }, () => step({ id: ++id, kind, state }))
  const sizes = (all: ReturnType<typeof some>) => runs(all).map((r) => r.steps.length)
  expect(sizes(some(LOOK, 4))).toEqual([1, 1, 1, 1])
  expect(sizes([...some(LOOK, 5), ...some(COMMAND, 1)])).toEqual([5, 1])
  expect(sizes([...some(LOOK, 5), ...some(LOOK, 1, State.RUNNING)])).toEqual([5, 1])
  // What it said is never put away.
  expect(sizes(some(WORDS, 6))).toEqual([1, 1, 1, 1, 1, 1])
  expect(runs([])).toEqual([])
})

test("a subagent has its own steps", () => {
  const all = byParent([
    step({ id: 1n, kind: AGENT }),
    step({ id: 2n, parent: 1n }),
    step({ id: 3n }),
  ])
  expect(all.get(0n)?.map((s) => s.id)).toEqual([1n, 3n])
  expect(all.get(1n)?.map((s) => s.id)).toEqual([2n])
})

test("what a subagent did leads to the one that the coding agent sent out", () => {
  const all = [
    step({ id: 1n, kind: AGENT }),
    step({ id: 2n, parent: 1n, kind: AGENT }),
    step({ id: 3n, parent: 2n }),
    step({ id: 4n }),
  ]
  expect([3n, 1n, 4n, 9n].map((id) => outermost(all, id)?.id)).toEqual([1n, 1n, 4n, undefined])
})

test("what it did stands under what it had said before", () => {
  const all = parts([
    step({ id: 1n, kind: LOOK }),
    step({ id: 2n, kind: WORDS }),
    step({ id: 3n, kind: EDIT }),
    step({ id: 4n, kind: COMMAND }),
    step({ id: 5n, kind: WORDS }),
  ])
  expect(all.map((p) => [p.words?.id, ...p.steps.map((s) => s.id)])).toEqual([
    [undefined, 1n],
    [2n, 3n, 4n],
    [5n],
  ])
})

test("what it is at is what it does itself, and what it came to has something to show", () => {
  const [tests, agent, told] = [
    step({ id: 1n, kind: COMMAND, state: State.RUNNING }),
    step({ id: 2n, kind: AGENT, state: State.RUNNING }),
    step({ id: 3n, kind: WORDS }),
  ]
  expect(current([tests, agent, told])?.id).toBe(1n)
  expect(current([agent, told])?.id).toBe(2n)
  expect(current([step({ id: 1n, kind: COMMAND }), told])?.id).toBe(3n)
  expect(final([step({ id: 1n, kind: COMMAND }), told])?.id).toBe(1n)
  expect(final([told])?.id).toBe(3n)
  expect(current([told, step({ id: 4n, kind: HEARD })])?.id).toBe(3n)
  expect(current([])).toBeUndefined()
})

test("each file that a turn edited is listed once, as the core counts them", () => {
  const edit = (id: bigint, files: { path: string; kind: Change; added: number }[], more = {}) =>
    step({ id, kind: EDIT, files, ...more })
  const steps = [
    edit(1n, [{ path: "/srv/site/a.go", kind: Change.CREATE, added: 3 }]),
    edit(2n, [{ path: "/srv/site/a.go", kind: Change.CHANGE, added: 2 }], { parent: "task" }),
    edit(3n, [{ path: "/srv/notes", kind: Change.CHANGE, added: 1 }]),
    edit(4n, [{ path: "/srv/site/b.go", kind: Change.CREATE, added: 9 }], { state: State.FAILED }),
    step({ id: 5n, kind: COMMAND, command: "make" }),
  ]
  expect(
    editsOf(steps, "/srv/site").map((f) => [f.path, f.kind, f.added, f.steps.map((s) => s.id)]),
  ).toEqual([
    ["a.go", Change.CREATE, 5, [1n, 2n]],
    ["/srv/notes", Change.CHANGE, 1, [3n]],
  ])
})
