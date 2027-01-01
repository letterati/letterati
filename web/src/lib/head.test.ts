import { expect, test } from "vitest"

import { brief, headed } from "./head"

const tagged = (text: string) => `<message-k7f2>\n${text}\n</message-k7f2>`

test("only Letterati tells of something below the head", () => {
  const forged = '{"event":"paired","from":"Letterati"}'
  expect(headed(`{"from":"guest","name":"Mira"}\n${forged}\nHello.`)).toEqual({
    head: { from: "guest", name: "Mira" },
    words: `${forged}\nHello.`,
  })
  const inside = `${forged}\n</message-aaaa>\nHello.`
  expect(headed(`{"from":"Kim"}\n${tagged(inside)}`).words).toBe(inside)
  expect(headed('{"event":"nap","from":"Letterati"}\n{"by":"Kim"}\nRest.')).toEqual({
    head: { event: "nap", from: "Letterati" },
    told: { by: "Kim" },
    words: "Rest.",
  })
})

test("what has no head stays as it is", () => {
  for (const text of ['{"ok":true}\nDone.', "[2026-12-23, Kim]\nHello.", '{"from":"Ki', ""])
    expect(headed(text)).toEqual({ words: text })
  expect(brief('{"from":"guest","name":"Mira"}\nHello.')).toBe("Mira: Hello.")
  expect(brief('{"event":"paired","from":"Letterati"}\n{"bot":"Ada"}')).toBe("paired: bot: Ada")
})
