import { create } from "@bufbuild/protobuf"
import { expect, test, vi } from "vitest"

import { CodingState as State, CodingTurnSchema } from "@rpc/letterati/v1/coding_agents_pb"

/** The core's next words, and its answers to what was asked. */
const core = vi.hoisted(() => ({
  tell: (() => {}) as (update: object) => void,
  answers: [] as ((turns: object[]) => void)[],
}))
vi.mock("./core", () => ({ listen: (heard: typeof core.tell) => (core.tell = heard) }))
vi.mock("./models", () => ({ queries: {} }))
vi.mock("./talk", () => ({}))
vi.mock("./coding", () => ({
  api: {
    listTurns: () =>
      new Promise((resolve) => {
        core.answers.push((turns) => resolve({ turns, more: false }))
      }),
  },
}))
const { load, watched } = await import("./turns")

const turn = (state: State) => create(CodingTurnSchema, { id: "a", state, afterEvent: 1n })
const told = (revision: bigint, running?: object) =>
  core.tell({
    rooms: [{ id: "room", codingAgent: { revision, turn: running }, formerCodingAgents: [] }],
  })

test("a turn that ends while the first ones are on their way is not left running", async () => {
  const { now } = watched("room")
  void load("room")
  told(1n, turn(State.RUNNING))
  told(2n)
  core.answers[0]!([turn(State.RUNNING)])
  await vi.waitFor(() => expect(core.answers).toHaveLength(2))
  core.answers[1]!([turn(State.DONE)])
  await vi.waitFor(() => expect(now.get()?.turns[0]?.state).toBe(State.DONE))
  // Nothing new, nothing asked.
  told(2n)
  expect(core.answers).toHaveLength(2)
})
