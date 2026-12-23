import { expect, test } from "vitest"

import en from "../../messages/en.json"
import zhHans from "../../messages/zh-Hans.json"

// Paraglide shows English where a translation is missing and says nothing.
test("every language has every message", () => {
  expect(Object.keys(zhHans).toSorted()).toEqual(Object.keys(en).toSorted())
})
