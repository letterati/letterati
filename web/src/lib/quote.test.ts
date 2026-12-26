import { expect, test } from "vitest"

import { quoteOf, readQuote } from "./quote"

test("a quote that was kept is read, and anything else is none", () => {
  const quote = { path: "a/b.go", line: 3, text: "x := 1", removed: true }
  expect(readQuote(JSON.stringify(quote))).toEqual(quote)
  expect(quoteOf({ path: "a", line: 1, text: "" })).toEqual({
    path: "a",
    line: 1,
    text: "",
    removed: false,
  })
  for (const kept of ["", "null", "{", '{"path":"a"}', '{"path":"a","line":"1","text":""}'])
    expect(readQuote(kept)).toBeUndefined()
})
