import { readdirSync, readFileSync } from "node:fs"
import { describe, expect, it } from "vitest"
import { tokens } from "@letterati/tokens"
import { contour } from "../src/contour.js"

/** Paper is square, what is pressed is a little soft, light bends without a corner, people are round. Nothing else has a radius. */
const root = new URL("../../../", import.meta.url),
  read = (p: string) => readFileSync(new URL(p, root), "utf8")
const allowed =
  /^(var\(--lt-radius-(sheet|control|light|oval)\)|calc\(var\(--lt-radius-control\) [*-] [\d.]+(px)?\)|inherit|50%|99px|0)$/
const radii = (css: string) =>
  [...css.replace(/\/\*[\s\S]*?\*\//g, "").matchAll(/border-radius:\s*([^;}]+)/g)].flatMap(
    ([, v]) => v!.trim().match(/(?:[a-z-]+\((?:[^()]|\([^()]*\))*\)|[^\s])+/g)!,
  )

it("has four shapes", () => {
  expect(tokens.radius).toEqual({
    "radius-sheet": "0px",
    "radius-control": "8px",
    "radius-light": "22px",
    "radius-oval": "50%",
  })
})
it.each(["packages/react/src/styles.css", "packages/shadcn/src/theme.css"])(
  "no other radius in %s",
  (f) => {
    const all = radii(read(f))
    expect(all.length).toBeGreaterThan(3)
    for (const v of all) expect(v).toMatch(allowed)
  },
)
it("no other radius in the cards; the phones are not ours", () => {
  for (const n of readdirSync(new URL("design-system/components", root)))
    if (!["HomeScreen", "MixedSetting"].includes(n))
      for (const v of radii(read(`design-system/components/${n}/preview.html`)))
        expect(v, n).toMatch(allowed)
})
it("no other radius in the workbench", () => {
  for (const f of readdirSync(new URL("preview/src/workbench", root)).filter((f) =>
    f.endsWith(".tsx"),
  ))
    for (const [c] of read(`preview/src/workbench/${f}`).matchAll(/\brounded(?:-[\w[\]().-]+)?/g))
      expect(["rounded-full", "rounded-(--lt-radius-light)"], `${f}: ${c}`).toContain(c)
})

/** Ways of doing things come from 1750, props do not: design-system/README.md, 拿做法，不拿道具 */
it("no costume and no robot among the icons", () => {
  for (const f of readdirSync(new URL("preview/src/workbench", root)).filter((f) =>
    f.endsWith(".tsx"),
  ))
    for (const [, names] of read(`preview/src/workbench/${f}`).matchAll(
      /import \{([^}]+)\} from 'lucide-react'/g,
    ))
      expect(names, f).not.toMatch(
        /Feather|Quill|Scroll\b|ScrollText|Stamp|Landmark|Sparkle|Wand|Bot\b|BotMessage|Brain/,
      )
})

describe("the bend of light", () => {
  const { points, length } = contour(700, 90, 22)
  it("stays in its box and is the same on every side", () => {
    for (const [x, y] of points) {
      expect(x).toBeGreaterThanOrEqual(-1e-9)
      expect(x).toBeLessThanOrEqual(700 + 1e-9)
      expect(y).toBeGreaterThanOrEqual(-1e-9)
      expect(y).toBeLessThanOrEqual(90 + 1e-9)
    }
    const near = (x: number, y: number) =>
      Math.min(...points.map((p) => Math.hypot(p[0] - x, p[1] - y)))
    for (const [x, y] of points) {
      expect(near(700 - x, y)).toBeLessThan(0.5)
      expect(near(x, 90 - y)).toBeLessThan(0.5)
    }
  })
  it("is no arc: it begins gently and goes further into the corner", () => {
    const into = (bend: number) =>
      Math.min(...contour(700, 90, 22, bend).points.map((p) => Math.hypot(p[0], p[1])))
    expect(into(2)).toBeCloseTo(22 * (Math.SQRT2 - 1), 1)
    expect(into(3.2)).toBeLessThan(into(2) * 0.7)
  })
  it("knows how long it is, and bears a box smaller than its bends", () => {
    expect(length).toBeGreaterThan(1500)
    expect(length).toBeLessThan(1580)
    expect(contour(10, 6, 22).points.every((p) => p.every(Number.isFinite))).toBe(true)
  })
})
