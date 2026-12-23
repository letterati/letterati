/** How a box of light bends: 2 would be a circle's arc. Above that the bend begins gently, and nowhere does a corner start. In CSS: superellipse(1.68). */
export const BEND = 3.2
export type Point = readonly [x: number, y: number, along: number]

/** Points round a box, clockwise from the left end of its top edge's bend, each with its distance along the line. */
export function contour(
  w: number,
  h: number,
  bendLength: number,
  bend = BEND,
): { points: Point[]; length: number } {
  const r = Math.max(0, Math.min(bendLength, w / 2, h / 2)),
    points: Point[] = []
  let along = 0
  const to = (x: number, y: number) => {
    const p = points.at(-1)
    if (p) {
      const d = Math.hypot(x - p[0], y - p[1])
      if (d < 0.01) return
      along += d
    }
    points.push([x, y, along])
  }
  const line = (x0: number, y0: number, x1: number, y1: number) => {
    const k = Math.max(1, Math.round(Math.hypot(x1 - x0, y1 - y0) / 5))
    for (let i = 1; i <= k; i++) to(x0 + ((x1 - x0) * i) / k, y0 + ((y1 - y0) * i) / k)
  }
  // from one side of a corner to the other; `sx`, `sy` say which corner, `down` whether it goes from flat to steep
  const turn = (cx: number, cy: number, sx: number, sy: number, down: boolean) => {
    for (let i = 0; i <= 22; i++) {
      const a = (((down ? 22 - i : i) / 22) * Math.PI) / 2
      to(cx + sx * r * Math.cos(a) ** (2 / bend), cy + sy * r * Math.sin(a) ** (2 / bend))
    }
  }
  turn(r, r, -1, -1, false)
  line(r, 0, w - r, 0)
  turn(w - r, r, 1, -1, true)
  line(w, r, w, h - r)
  turn(w - r, h - r, 1, 1, false)
  line(w - r, h, r, h)
  turn(r, h - r, -1, 1, true)
  line(0, h - r, 0, r)
  return {
    points,
    length:
      along + Math.hypot(points[0]![0] - points.at(-1)![0], points[0]![1] - points.at(-1)![1]),
  }
}
