import { expect, test } from "vitest"

import { begin, changed, follow } from "./shared-memory"

const first = { version: 1, text: "Nine o’clock." }
const second = { version: 2, text: "Ten o’clock." }

test("what one writes about a group is never lost to what the agent writes", () => {
  // Nothing was written yet, so it is as the agent has it.
  expect(follow(begin(first), second)).toEqual(begin(second))

  const mine = { ...begin(first), to: "Nine, at the lake." }
  const met = follow(mine, second)
  expect(met).toEqual({ from: second, to: mine.to, clash: true })
  // It is said until it is settled, whatever comes then.
  expect(follow(met, { version: 3, text: second.text }).clash).toBe(true)
  expect(changed(follow(met, { version: 3, text: mine.to }))).toBe(false)
})

test("one’s own words coming back are no clash, though one went on writing", () => {
  const on = { ...begin(first), to: "Ten o’clock. Bring the pump." }
  expect(follow(on, second, second.text)).toEqual({ from: second, to: on.to, clash: false })
})
