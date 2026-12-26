import { readFileSync } from "node:fs"
import { expect, it } from "vitest"
import * as L from "../src"

it.each(Object.keys(L.strings))("%s has every word English has", (l) => {
  expect(Object.keys(L.strings[l]!).toSorted()).toEqual(Object.keys(L.strings.en!).toSorted())
  for (const v of Object.values(L.strings[l]!))
    expect(typeof v === "function" ? v("x" as never) : v).toBeTruthy()
})

it("styles use only variables that tokens define", () => {
  const css = readFileSync(new URL("../src/styles.css", import.meta.url), "utf8"),
    defined = readFileSync(new URL("../../tokens/dist/tokens.css", import.meta.url), "utf8")
  // a name without lt- is a component's own
  for (const [, v] of css.matchAll(/var\(--(lt-[\w-]+)\)/g))
    expect(defined, `--${v}`).toMatch(new RegExp(`--${v}\\s*:`))
  expect(css).not.toMatch(/#[0-9a-f]{3,8}\b/i)
})
