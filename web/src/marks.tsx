import type { ReactNode } from "react"

const mark = (d: string, width: number, turns = 1) => (
  <svg
    viewBox="-12 -12 24 24"
    fill="none"
    stroke="currentColor"
    strokeWidth={width}
    strokeLinecap="round"
    strokeLinejoin="round"
    aria-hidden
  >
    {Array.from({ length: turns }, (_, i) => (
      // oxlint-disable-next-line react/no-array-index-key -- the same stroke, turned
      <path key={i} d={d} transform={`rotate(${(i * 360) / turns})`} />
    ))}
  </svg>
)

/** What the coding agents have in the place of a letter, which is how one
 * tells a program from somebody. They are stand-ins, not the vendors' logos. */
export const marks: Record<"burst" | "box" | "ring" | "pi", ReactNode> = {
  burst: mark("M0-3.4V-10.6", 2.3, 10),
  box: mark("M-9-5.5 0-11 9-5.5v11L0 11-9 5.5ZM-9-5.5 0 0 9-5.5M0 0v11", 2),
  pi: mark("M-10-6.5Q-8.5-9-5.5-9H10M-4-9Q-4 3-8 9.5M4.5-9V5Q4.5 9.5 9 8.5", 2.3),
  ring: mark("M6.5 0A6.5 6.5 0 1 1-6.5 0 6.5 6.5 0 0 1 6.5 0ZM-6.9.6A11.5 2.2-20 1 0 5.7-4", 2),
}
