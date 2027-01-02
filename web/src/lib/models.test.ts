import { create, type MessageInitShape } from "@bufbuild/protobuf"
import { timestampFromMs } from "@bufbuild/protobuf/wkt"
import { expect, test, vi } from "vitest"

import { AgentSchema } from "@rpc/letterati/v1/agents_pb"
import {
  GetModelsResponseSchema,
  ModelListSchema,
  type ModelOutageSchema,
  ModelProblem_Kind as Kind,
} from "@rpc/letterati/v1/models_pb"

vi.mock("./core", () => ({ listen: () => {}, transport: {} }))
const {
  effortsOf,
  firstOf,
  model: offered,
  servesNow,
  troubleOf,
  usesOf,
} = await import("./models")

const swift = { provider: "openrouter", model: "swift" }
const wren = { provider: "openrouter", model: "wren" }
const owl = { provider: "gemini", model: "owl" }
const lost = { provider: "lost", model: "dodo" }

const known = (...outages: MessageInitShape<typeof ModelOutageSchema>[]) =>
  create(GetModelsResponseSchema, {
    providers: [
      { id: "openrouter", connected: true },
      { id: "gemini", connected: true },
      { id: "lost", connected: false },
    ],
    outages,
  })
const outage = (kind: Kind, model: string, until?: number) => ({
  problem: { kind, provider: "openrouter" },
  model,
  until: until === undefined ? undefined : timestampFromMs(until),
})

test("the first that is not in trouble is the one in use", () => {
  expect(servesNow([swift, owl], known())).toBe(swift)
  expect(servesNow([swift, wren, owl], known(outage(Kind.UNAVAILABLE, "swift", 5_000)))).toBe(wren)
  expect(servesNow([swift, wren, owl], known(outage(Kind.AUTH, "", 5_000)))).toBe(owl)
  expect(servesNow([lost], known())).toBeUndefined()
})

test("trouble with a provider is trouble with all of its models", () => {
  const all = known(outage(Kind.LIMIT, "", 5_000))
  expect(troubleOf(wren, all)).toEqual({ kind: Kind.LIMIT, stuck: true, until: 5_000 })
  expect(troubleOf(owl, all)).toBeUndefined()
  expect(troubleOf(lost, all)).toEqual({ kind: Kind.NOT_CONNECTED, stuck: true })
})

test("what passes by itself may be over once its time is up, and the rest is not", () => {
  expect(troubleOf(swift, known(outage(Kind.RATE_LIMITED, "swift")))).toBeUndefined()
  expect(troubleOf(swift, known(outage(Kind.NO_MODEL, "swift")))?.kind).toBe(Kind.NO_MODEL)
  // What the user has to do is told before what they can only wait for.
  const both = known(outage(Kind.UNAVAILABLE, "swift", 5_000), outage(Kind.AUTH, ""))
  expect(troubleOf(swift, both)?.kind).toBe(Kind.AUTH)
})

test("a model that does not take its effort is in trouble with that one only", () => {
  const all = known({ ...outage(Kind.EFFORT, "swift"), effort: "max" })
  expect(troubleOf({ ...swift, effort: "max" }, all)).toMatchObject({
    kind: Kind.EFFORT,
    stuck: true,
  })
  expect(troubleOf({ ...swift, effort: "low" }, all)).toBeUndefined()
  expect(troubleOf(swift, all)).toBeUndefined()
})

test("the efforts there are to choose are those a model takes, and the one that is set", () => {
  const all = known()
  all.providers[0]!.efforts = ["low", "high"]
  const offer = {
    data: [
      offered("openrouter", "swift", "Swift", false, ["none", "max"]),
      offered("openrouter", "wren", "Wren", false, []),
    ],
    isPending: false,
  }
  expect(effortsOf(swift, all, offer)).toEqual(["none", "max"])
  expect(effortsOf({ ...swift, effort: "low" }, all, offer)).toEqual(["low", "none", "max"])
  expect(effortsOf(wren, all, offer)).toEqual([])
  expect(effortsOf({ ...wren, effort: "low" }, all, offer)).toEqual(["low"])
  // Where the list does not have it, they are those that are known of it, or the provider's.
  expect(effortsOf({ ...swift, model: "robin", efforts: [] }, all, offer)).toEqual([])
  expect(effortsOf({ ...swift, model: "robin" }, all, offer)).toEqual(["low", "high"])
  expect(effortsOf(swift, all)).toEqual(["low", "high"])
  expect(effortsOf(swift, all, { isPending: true })).toEqual([])
})

test("what a provider is used for follows from the lists", () => {
  const all = create(GetModelsResponseSchema, {
    chat: { models: [swift, owl] },
    search: { models: [] },
    hearing: { models: [{ provider: "gemini", model: "ears" }] },
  })
  const ada = create(AgentSchema, { name: "Ada", chat: { models: [wren] }, search: { models: [] } })
  const noor = create(AgentSchema, { name: "Noor", search: { models: [swift, owl] } })
  const uses = (provider: string) =>
    usesOf(provider, all, [ada, noor]).map(({ use, agent }) => [use, agent?.name])
  expect(uses("openrouter")).toEqual([
    ["chat", undefined],
    ["chat", "Ada"],
    ["search", "Noor"],
  ])
  expect(uses("gemini")).toEqual([
    ["chat", undefined],
    ["hearing", undefined],
    ["search", "Noor"],
  ])
  expect(uses("openai")).toEqual([])
})

test("what is not connected is passed over", () => {
  const all = known()
  all.chat = create(ModelListSchema, { models: [lost, owl] })
  expect(firstOf(all)).toMatchObject(owl)
  all.chat = create(ModelListSchema, { models: [lost] })
  expect(firstOf(all)).toBeUndefined()
})
