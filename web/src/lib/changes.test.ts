import { expect, test } from "vitest"

import { TextPiece_Kind as Kind } from "@rpc/letterati/v1/agents_pb"

import { glimpse, textOf } from "./changes"

const same = (text: string) => ({ kind: Kind.UNSPECIFIED, text })
const gone = (text: string) => ({ kind: Kind.REMOVED, text })
const come = (text: string) => ({ kind: Kind.ADDED, text })

test("a version is read out of what it changed", () => {
  const pieces = [same("## Home\n"), gone("- Oslo\n"), come("- **Kyoto**\n"), same("- Tea")]
  expect(textOf(pieces)).toBe("## Home\n- **Kyoto**\n- Tea")
  expect(glimpse(pieces)).toEqual({ was: "Oslo", now: "Kyoto" })
  expect(glimpse([same("- Tea\n"), come("\n## Work\n\n1. Ask first")])).toEqual({
    was: "",
    now: "Ask first",
  })
  expect(glimpse([gone("Tea")])).toEqual({ was: "Tea", now: "" })
  expect(glimpse([])).toEqual({ was: "", now: "" })
})
