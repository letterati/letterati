import { expect, test } from "vitest"

import { callsIn } from "@/context-text"

test("only what was called is taken for a call", () => {
  const call = 'say {"text":["One.\\n\\n- a","Two"]}'
  expect(callsIn(call, 0)).toEqual({ thought: call, calls: [] })
  expect(callsIn(`First this.\n${call}`, 1)).toEqual({
    thought: "First this.",
    calls: [{ name: "say", args: { text: ["One.\n\n- a", "Two"] } }],
  })
  // What cannot be read, or would not be the same afterwards, is left as it came.
  expect(callsIn('say {"text":', 1)).toBeUndefined()
  expect(callsIn('read {"id":12345678901234567890}', 1)).toBeUndefined()
})
