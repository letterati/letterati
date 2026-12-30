import { create } from "@bufbuild/protobuf"
import { expect, test, vi } from "vitest"

import {
  CodingState as State,
  CodingStep_Kind as Kind,
  CodingTurnSchema,
} from "@rpc/letterati/v1/coding_agents_pb"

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
const told = (revision: bigint, running?: object, tasks: object[] = []) =>
  core.tell({
    rooms: [
      { id: "room", codingAgent: { revision, turn: running, tasks }, formerCodingAgents: [] },
    ],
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

  // Later ones are asked for as they begin, and again only when a subagent of an
  // earlier one has ended.
  const later = create(CodingTurnSchema, { id: "b", state: State.RUNNING })
  const agent = [{ step: { id: 7n, kind: Kind.AGENT } }]
  told(3n, later, agent)
  await vi.waitFor(() => expect(core.answers).toHaveLength(3))
  core.answers[2]!([turn(State.DONE), later])
  await vi.waitFor(() => expect(now.get()?.turns).toHaveLength(2))
  told(4n, later, agent)
  expect(core.answers).toHaveLength(3)
  told(5n, later)
  expect(core.answers).toHaveLength(4)
})
