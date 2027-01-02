import { create } from "@bufbuild/protobuf"
import { expect, test, vi } from "vitest"

import {
  CodingProblem_Kind as Problem,
  CodingProblemSchema,
  CodingState as State,
  CodingStandingSchema,
  CodingStepSchema,
  CodingVendor,
} from "@rpc/letterati/v1/coding_agents_pb"
import { GrantMode, SpaceSchema } from "@rpc/letterati/v1/spaces_pb"

// Neither a browser nor a core is here.
vi.mock("./core", () => ({ transport: {}, listen: () => {} }))
vi.mock("./look", () => ({ locale: { get: () => "en" } }))
vi.mock("./rooms", () => ({ known: () => {} }))
vi.mock("./talk", () => ({ zone: "UTC", useTalk: () => {} }))
vi.stubGlobal("localStorage", { getItem: () => null, setItem: () => {} })
vi.stubGlobal("window", { addEventListener: () => {} })
const { noted, offered, readChoices, remembered, trouble } = await import("./coding")
const { merge } = await import("./turns")

const model = (id: string) => ({ id, name: id.toUpperCase(), provider: "", efforts: ["high"] })
const swift = model("swift")

test("what was chosen last is only taken as far as it makes sense", () => {
  const none = { spaceId: "", made: "", directories: {}, settings: {}, models: {}, usual: {} }
  for (const kept of [null, "", "{", "null", "3", '{"directories":[],"settings":3}'])
    expect(readChoices(kept)).toEqual(none)
  const settings = { model: "m", effort: "", free: true }
  const good = {
    spaceId: "s",
    made: "s /srv",
    directories: { s: "/srv" },
    settings: { codex: settings },
    models: { pi: [swift] },
    usual: { "s pi": { model: swift, effort: "high" }, "s claude": { effort: "" } },
  }
  expect(readChoices(JSON.stringify(good))).toEqual(good)
  const odd = {
    ...good,
    directories: { s: "/srv", t: 3 },
    settings: { codex: settings, claude: null, other: { model: 1 } },
    models: { pi: [swift, "m", { ...swift, efforts: [1] }], codex: "m" },
    usual: { ...good.usual, "t pi": { model: swift }, "s claude": { model: "m", effort: "" } },
  }
  expect(readChoices(JSON.stringify(odd))).toEqual(good)
})

test("a room names its model by what was found and chosen before", () => {
  const nothing = readChoices(null)
  const ready = { installed: true, signedIn: true, model: "swift", effort: "high" }
  const standing = (of: object) => create(CodingStandingSchema, { ...ready, ...of })
  const now = noted({ ...nothing, models: { pi: [model("wren"), swift] } }, "s", [
    standing({ vendor: CodingVendor.PI, models: [model("robin"), swift] }),
    standing({ vendor: CodingVendor.CODEX, models: [] }),
    standing({ vendor: CodingVendor.CLAUDE, model: "", effort: "" }),
    standing({ vendor: CodingVendor.ANTIGRAVITY, signedIn: false }),
  ])
  const known = remembered(now, "s", "pi", "")
  expect(known).toEqual({ model: "swift", effort: "high", models: [swift, model("wren")] })
  expect(remembered(now, "s", "pi", "wren")).toEqual(known)
  // A name the machine does not explain is still one.
  expect(remembered(now, "s", "codex", "")?.models.map((o) => o.name)).toEqual(["swift"])
  expect(remembered(now, "s", "claude", "")).toEqual({ model: "", effort: "", models: [] })

  // Then the machine is to be asked.
  expect(remembered(now, "s", "pi", "robin")).toBeUndefined()
  expect(remembered(now, "s", "antigravity", "")).toBeUndefined()
  expect(remembered(now, "t", "pi", "")).toBeUndefined()

  // What was found before stays where it cannot be found out now.
  const failed = standing({ vendor: CodingVendor.PI, failure: "no answer" })
  expect(noted(now, "s", [failed])).toEqual(now)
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
  // Why a compaction failed is only told.
  const told = new Set([Problem.NOTHING, Problem.LATE])
  expect(all.every((t, i) => t.text && (t.todo || told.has(kinds[i]!)))).toBe(true)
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
