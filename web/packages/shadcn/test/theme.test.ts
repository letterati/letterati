import { readFileSync } from "node:fs"
import { expect, it } from "vitest"

const css = readFileSync(new URL("../src/theme.css", import.meta.url), "utf8")
const defined = readFileSync(new URL("../../tokens/dist/tokens.css", import.meta.url), "utf8")

it("uses only variables that tokens define, and no colour of its own", () => {
  for (const [, v] of css.matchAll(/var\(--(lt-[\w-]+)\)/g))
    expect(defined, v).toMatch(new RegExp(`--${v}\\s*:`))
  expect(css.replace(/\/\*[\s\S]*?\*\//g, "").replaceAll("#0000", "")).not.toMatch(
    /#[0-9a-f]{3,8}\b|oklch\(|rgb/i,
  )
})

it("leaves Radix out: the workbench stands on Base UI", () => {
  expect(readFileSync(new URL("../../../pnpm-lock.yaml", import.meta.url), "utf8")).not.toMatch(
    /radix-ui/,
  )
})
