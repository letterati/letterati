import { readFileSync } from "node:fs"
import { describe, expect, it } from "vitest"
import { tokens } from "@letterati/tokens"
import { letteratiDay, letteratiNight } from "../src/shiki"

const css = readFileSync(new URL("../src/theme.css", import.meta.url), "utf8")
const defined = readFileSync(new URL("../../tokens/dist/tokens.css", import.meta.url), "utf8")

it("uses only variables that tokens define, and no colour of its own", () => {
  for (const [, v] of css.matchAll(/var\(--(lt-[\w-]+)\)/g))
    expect(defined, v).toMatch(new RegExp(`--${v}\\s*:`))
  expect(css.replace(/\/\*[\s\S]*?\*\//g, "").replaceAll("#0000", "")).not.toMatch(
    /#[0-9a-f]{3,8}\b|oklch\(|rgb/i,
  )
})

it("gives every state a Tailwind colour", () => {
  for (const n of [
    "waiting",
    "on-waiting",
    "stuck",
    "danger",
    "fault",
    "removed",
    "caution",
    "working",
    "done",
    "added",
  ])
    expect(css).toContain(`--color-${n}: var(--lt-${n});`)
})

it("maps every name shadcn/ui uses, so that a new app writes no list of its own", () => {
  const names = [...css.matchAll(/^  --((?!radius)[a-z-]+): var\(--lt-/gm)]
    .map(([, n]) => n!)
    .filter((n) => !/^(color|font|radius|shadow|background-color)-/.test(n))
  expect(names).not.toHaveLength(0)
  for (const n of names) expect(css, n).toContain(`--color-${n}: var(--${n});`)
})

it("leaves Radix out: the workbench stands on Base UI", () => {
  expect(readFileSync(new URL("../../../pnpm-lock.yaml", import.meta.url), "utf8")).not.toMatch(
    /radix-ui/,
  )
})

describe.each([
  ["day", letteratiDay],
  ["night", letteratiNight],
] as const)("Shiki, %s", (th, theme) => {
  it("keeps red out of code", () => {
    expect(JSON.stringify(theme)).not.toContain(tokens.color.rubric[th])
  })
})
