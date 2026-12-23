import { expect, test, vi } from "vitest"

import { SpaceAction_Kind as Kind, SpaceAction_State as State } from "@rpc/letterati/v1/spaces_pb"

vi.mock("./spaces", () => ({ api: {}, logKey: [] }))
const { outcome } = await import("./space-log")

const { COMMAND, CHANGE } = Kind

test("only what simply went well needs no word", () => {
  const quiet = Object.values(State).filter(
    (state) =>
      typeof state === "number" &&
      outcome({ kind: COMMAND, state, exitCode: 0 }, true) === undefined,
  )
  expect(quiet).toEqual([State.DONE, State.EXITED])
  expect(outcome({ kind: COMMAND, state: State.EXITED, exitCode: 3 }, true)).toContain("3")
})

test("nobody says that something runs on a machine out of reach", () => {
  const open = { kind: COMMAND, state: State.RUNNING, exitCode: 0 }
  expect(outcome(open, false)).not.toBe(outcome(open, true))
})

test("a file is not said to have been started", () => {
  const failed = { state: State.FAILED, exitCode: 0 }
  expect(outcome({ ...failed, kind: CHANGE }, true)).not.toBe(
    outcome({ ...failed, kind: COMMAND }, true),
  )
})
