import { expect, test } from "vitest"

import en from "../../messages/en.json"
import zhHans from "../../messages/zh-Hans.json"

// Paraglide shows English where a translation is missing and says nothing.
test("every language has every message", () => {
  expect(Object.keys(zhHans).toSorted()).toEqual(Object.keys(en).toSorted())
})

// The browser sets Chinese and Latin apart by itself, and a typed space is wider
// than that: with some typed, two lines beside each other do not look alike. It
// does nothing beside a slash or a dot, so paths and addresses keep theirs.
test("no spaces are typed between Chinese and Latin", () => {
  const paths = /\{(?:directory|path)\}|[!-~]*[/.][!-~]*/g
  const typed = /\p{Script=Han} [\w{]|[\w}] \p{Script=Han}/u
  const all = Object.values(zhHans).map((text) => JSON.stringify(text))
  expect(all.filter((text) => typed.test(text.replace(paths, "/")))).toEqual([])
})
