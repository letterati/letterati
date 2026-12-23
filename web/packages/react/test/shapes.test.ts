import { readFileSync } from "node:fs"
import { describe, expect, it } from "vitest"
import { tokens } from "@letterati/tokens"
import { contour } from "../src/contour"

/** Paper is square, what is pressed is a little soft, light bends without a corner, people are round. Nothing else has a radius. */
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
it.each(["react/src/styles.css", "shadcn/src/theme.css"])("no other radius in %s", (f) => {
  const all = radii(readFileSync(new URL(`../../${f}`, import.meta.url), "utf8"))
  expect(all.length).toBeGreaterThan(3)
  for (const v of all) expect(v).toMatch(allowed)
})

describe("the bend of light", () => {
  const { points, length } = contour(700, 90, 22)
  const nearest = (to: typeof points, x: number, y: number) =>
    Math.min(...to.map((p) => Math.hypot(p[0] - x, p[1] - y)))
  const into = (bend: number) => nearest(contour(700, 90, 22, bend).points, 0, 0)
  it("stays in its box and is the same on every side", () => {
    for (const [x, y] of points) {
      expect(x).toBeGreaterThanOrEqual(-1e-9)
      expect(x).toBeLessThanOrEqual(700 + 1e-9)
      expect(y).toBeGreaterThanOrEqual(-1e-9)
      expect(y).toBeLessThanOrEqual(90 + 1e-9)
    }
    for (const [x, y] of points) {
      expect(nearest(points, 700 - x, y)).toBeLessThan(0.5)
      expect(nearest(points, x, 90 - y)).toBeLessThan(0.5)
    }
  })
  it("is no arc: it begins gently and goes further into the corner", () => {
    expect(into(2)).toBeCloseTo(22 * (Math.SQRT2 - 1), 1)
    expect(into(3.2)).toBeLessThan(into(2) * 0.7)
  })
  it("knows how long it is, and bears a box smaller than its bends", () => {
    expect(length).toBeGreaterThan(1500)
    expect(length).toBeLessThan(1580)
    expect(contour(10, 6, 22).points.every((p) => p.every(Number.isFinite))).toBe(true)
  })
})
