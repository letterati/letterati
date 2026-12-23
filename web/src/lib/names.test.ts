import { expect, test } from "vitest"

import { joined } from "./names"

test("names are joined as the language does", () => {
  const names = ["Ferney", "Cirey", "Voltaire"]
  expect([0, 1, 2, 3].map((n) => joined(names.slice(0, n), "en"))).toEqual([
    "",
    "Ferney",
    "Ferney and Cirey",
    "Ferney, Cirey and Voltaire",
  ])
  expect([0, 1, 2, 3].map((n) => joined(names.slice(0, n), "zh-Hans"))).toEqual([
    "",
    "Ferney",
    "Ferney和Cirey",
    "Ferney、Cirey和Voltaire",
  ])
})
