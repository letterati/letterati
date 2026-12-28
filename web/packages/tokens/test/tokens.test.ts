import { readFileSync } from "node:fs"
import { describe, expect, it } from "vitest"
import { cssVar, themes, tokens } from "@letterati/tokens"

const css = readFileSync(new URL("../dist/tokens.css", import.meta.url), "utf8")
type Name = keyof typeof tokens.color
const lum = (hex: string) => {
  const [r, g, b] = [1, 3, 5].map((i) => {
    const c = parseInt(hex.slice(i, i + 2), 16) / 255
    return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4
  })
  return 0.2126 * r! + 0.7152 * g! + 0.0722 * b!
}
const ratio = (a: string, b: string) => {
  const [x, y] = [lum(a), lum(b)].toSorted((p, q) => q - p)
  return (x! + 0.05) / (y! + 0.05)
}

/** What is written, and on what: every pair the interface may use can be read. */
const states: Name[] = [
  "waiting",
  "stuck",
  "danger",
  "fault",
  "removed",
  "caution",
  "working",
  "done",
  "added",
]
const pages: Name[] = ["paper", "sheet", "wrapper"]
const text: [Name, Name][] = [
  ...(["ink", "ink-soft", "rubric", "action", ...states] as Name[]).flatMap((f) =>
    pages.map((b) => [f, b] as [Name, Name]),
  ),
  ...(["ink", "ink-soft", "action", ...states] as Name[]).map((f) => [f, "wash"] as [Name, Name]),
  ["ink", "wash-deep"],
  ["ink-soft", "wash-deep"],
  ...(["paper", "sheet", "wash"] as Name[]).flatMap(
    (b) =>
      [
        ["code-keyword", b],
        ["code-value", b],
      ] as [Name, Name][],
  ),
  ["ink", "sugar"],
  ["on-prussian", "prussian"],
  ["on-action", "action"],
  ["on-action", "action-deep"],
  ["on-rubric", "rubric"],
  ["on-waiting", "waiting"],
]
const edges: [Name, Name][] = (["border", "focus"] as Name[]).flatMap((f) =>
  pages.map((b) => [f, b] as [Name, Name]),
)

describe.each(themes)("contrast, %s", (th) => {
  it.each(text)("%s on %s is at least 4.5:1", (f, b) =>
    expect(ratio(tokens.color[f][th], tokens.color[b][th])).toBeGreaterThanOrEqual(4.5),
  )
  it.each(edges)("%s on %s is at least 3:1", (f, b) =>
    expect(ratio(tokens.color[f][th], tokens.color[b][th])).toBeGreaterThanOrEqual(3),
  )
})

describe.each(themes)("code in a diff, %s", (th) => {
  const mixed = (over: Name, on: Name) =>
    "#" +
    [1, 3, 5]
      .map((i) => {
        const [a, b] = [over, on].map((n) => parseInt(tokens.color[n][th].slice(i, i + 2), 16))
        return Math.round(a! * 0.1 + b! * 0.9)
          .toString(16)
          .padStart(2, "0")
      })
      .join("")
  const inks: Name[] = ["ink", "ink-soft", "code-keyword", "code-value"]
  it.each(inks.flatMap((f) => (["paper", "wash"] as const).map((b) => [f, b] as const)))(
    "%s can be read on %s where lines were added or removed",
    (f, b) => {
      for (const sign of ["added", "removed"] as const)
        expect(ratio(tokens.color[f][th], mixed(sign, b)), sign).toBeGreaterThanOrEqual(4.5)
    },
  )
})

describe("states", () => {
  const source = JSON.parse(readFileSync(new URL("../tokens.json", import.meta.url), "utf8")).color
    .tokens as { name: string; value: Record<string, string> }[]
  it.each([...states, "on-waiting"])("%s says what it means and borrows its colour", (n) => {
    for (const v of Object.values(source.find((t) => t.name === n)!.value))
      expect(v).toMatch(/^\{(cinnabar|on-rubric|sienna|verdigris)\}$/)
  })
})

describe("tokens.css", () => {
  it("prefixes every variable", () => {
    for (const [, n] of css.matchAll(/(?<![\w-])--([a-z][\w-]*)/g)) expect(n).toMatch(/^lt-/)
  })
  it("defines every variable it uses", () => {
    const defined = new Set([...css.matchAll(/(?:^|[\s{;])--([\w-]+)\s*:/g)].map((m) => m[1]))
    for (const [, used] of css.matchAll(/var\(--([\w-]+)\)/g))
      expect(defined, `--${used}`).toContain(used)
  })
  it("names tokens as cssVar does", () => {
    expect(cssVar("ink")).toBe("var(--lt-ink)")
    expect(() => cssVar("nope" as never)).toThrow("No such token")
  })
})
