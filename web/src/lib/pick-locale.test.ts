import { expect, test } from "vitest"

import { pickLocale } from "./pick-locale"

test.each([
  [null, ["zh-CN", "en"], "zh-Hans"],
  [null, ["zh-Hans-SG"], "zh-Hans"],
  [null, ["fr-FR", "zh-CN", "en-US"], "zh-Hans"],
  [null, ["en-GB", "zh-CN"], "en"],
  [null, ["fr-FR"], "en"],
  [null, [], "en"],
  ["en", ["zh-CN"], "en"],
  ["klingon", ["zh-CN"], "zh-Hans"],
])("kept %s, browser %j: %s", (kept, browser, want) => {
  expect(pickLocale(kept, browser)).toBe(want)
})
