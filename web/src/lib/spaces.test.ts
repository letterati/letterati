import { create } from "@bufbuild/protobuf"
import { expect, test, vi } from "vitest"

import {
  ConnectionProblem_Kind as Problem,
  type Space,
  SpaceSchema,
  SpaceState as State,
} from "@rpc/letterati/v1/spaces_pb"

// Neither a browser nor a core is here.
vi.mock("./core", () => ({ transport: {}, listen: () => {} }))
vi.mock("./models", () => ({ queries: {} }))
const { isNew, standing } = await import("./spaces")

const cloud = (more: object): Space => create(SpaceSchema, { kibotos: {}, enabled: true, ...more })

test("how a machine of Kibotos Cloud stands is told apart", () => {
  const all = [
    cloud({ state: State.PREPARING }),
    cloud({ state: State.CONNECTED }),
    cloud({ state: State.STOPPED }),
    cloud({ state: State.STARTING }),
    cloud({ state: State.DISABLED, enabled: false }),
    ...[
      Problem.API_KEY,
      Problem.PERMISSION,
      Problem.LIMIT,
      Problem.CAPACITY,
      Problem.CLOUD,
      Problem.GONE,
      Problem.FAILED,
    ].map((kind) => cloud({ state: State.FAILED, problem: { kind } })),
  ].map(standing)
  expect(new Set(all.map((s) => s.word)).size).toBe(all.length)
  // While its agent is away it rests, and nobody has disabled it.
  expect(standing(cloud({ state: State.DISABLED })).word).toBe(
    standing(cloud({ state: State.STOPPED })).word,
  )
})

test("nobody has to let the core in to a machine that it made", () => {
  const state = State.CONNECTING
  expect(isNew(create(SpaceSchema, { state }))).toBe(true)
  expect(isNew(create(SpaceSchema, { state, container: {} }))).toBe(false)
  expect(isNew(cloud({ state }))).toBe(false)
})
