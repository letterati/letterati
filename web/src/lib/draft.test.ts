import { expect, test } from "vitest"

import { isBlank, isUntouched, read } from "./draft"

test("a draft from another version, or a broken one, is read as far as it goes", () => {
  expect(read('{"name":"Ferney","text":7,"face":"x"}')).toEqual({
    name: "Ferney",
    text: "",
    sign: "",
    place: "",
    about: "",
  })
  for (const kept of [null, "null", "{", "[]", '"x"']) expect(isBlank(read(kept))).toBe(true)
})

test("an erased letter is not one that was never written", () => {
  expect(isUntouched(read(null))).toBe(true)
  expect(isUntouched(read('{"name":""}'))).toBe(false)
})
