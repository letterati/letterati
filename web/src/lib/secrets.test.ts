import { create } from "@bufbuild/protobuf"
import { expect, test, vi } from "vitest"

import { SecretRequest_State as State, SecretRequestSchema } from "@rpc/letterati/v1/secrets_pb"

import { later } from "./secrets"

vi.mock("./core", () => ({ listen: () => {}, transport: {} }))

const request = (state: State, tries: number) => create(SecretRequestSchema, { state, tries })

test("an answer that comes late does not hide that the command failed", () => {
  const failed = request(State.OPEN, 2)
  expect(later(failed, request(State.RUNNING, 2))).toBe(failed)

  const again = request(State.SENDING, 3)
  expect(later(failed, again)).toBe(again)
  const runs = request(State.RUNNING, 3)
  expect(later(again, runs)).toBe(runs)
})
