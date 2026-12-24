import { create } from "@bufbuild/protobuf"
import { expect, test, vi } from "vitest"

import {
  CodingProblem_Kind as Problem,
  CodingProblemSchema,
  CodingState as State,
  CodingStepSchema,
} from "@rpc/letterati/v1/coding_agents_pb"
import { GrantMode, SpaceSchema } from "@rpc/letterati/v1/spaces_pb"

// Neither a browser nor a core is here.
vi.mock("./core", () => ({ transport: {}, listen: () => {} }))
vi.mock("./look", () => ({ locale: { get: () => "en" } }))
vi.mock("./rooms", () => ({ known: () => {} }))
vi.mock("./talk", () => ({ zone: "UTC", useTalk: () => {} }))
vi.stubGlobal("localStorage", { getItem: () => null, setItem: () => {} })
vi.stubGlobal("window", { addEventListener: () => {} })
const { offered, readChoices, trouble } = await import("./coding")
const { merge } = await import("./turns")

test("what was chosen last is only taken as far as it makes sense", () => {
  const none = { spaceId: "", directories: {}, settings: {}, models: {} }
  for (const kept of [null, "", "{", "null", "3", '{"directories":[],"settings":3}'])
    expect(readChoices(kept)).toEqual(none)
  const settings = { model: "m", effort: "", free: true }
  const good = {
    spaceId: "s",
    directories: { s: "/srv" },
    settings: { codex: settings },
    models: { pi: ["m"] },
  }
  expect(readChoices(JSON.stringify(good))).toEqual(good)
  const odd = {
    ...good,
    directories: { s: "/srv", t: 3 },
    settings: { codex: settings, claude: null, other: { model: 1 } },
    models: { pi: ["m", 3], codex: "m" },
  }
  expect(readChoices(JSON.stringify(odd))).toEqual(good)
})

const space = (id: string, ...modes: GrantMode[]) =>
  create(SpaceSchema, { id, grants: modes.map((mode) => ({ mode })) })

test("an agent’s own Space is not offered", () => {
  const all = [
    space("free"),
    space("shared", GrantMode.AUTHORIZED, GrantMode.AUTHORIZED),
    space("own", GrantMode.EXCLUSIVE),
  ]
  expect(offered(all).map((s) => s.id)).toEqual(["free", "shared"])
})

test("each problem says what is so and what to do", () => {
  const of = { name: "Codex", space: "Workshop", directory: "/srv" }
  const kinds = Object.values(Problem).filter((kind) => typeof kind === "number")
  const all = kinds.map((kind) => trouble(create(CodingProblemSchema, { kind }), of))
  expect(all.every((t) => t.text && t.todo)).toBe(true)
  expect(new Set(all.map((t) => t.text)).size).toBe(
    kinds.filter((k) => k !== Problem.UNSPECIFIED).length,
  )
})

const step = (id: bigint, state = State.DONE) => create(CodingStepSchema, { id, state })

test("a step that changed keeps its place", () => {
  const have = [step(1n), step(2n, State.RUNNING), step(9n)]
  const over = step(2n)
  const next = merge(have, [step(10n), over])
  expect(next.map((s) => s.id)).toEqual([1n, 2n, 9n, 10n])
  expect(next[0]).toBe(have[0])
  expect(next[1]).toBe(over)
  expect(merge(have, [])).toBe(have)
})
