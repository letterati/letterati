import { plain } from "./plain"

/** One line of a file, or what stands between two pieces of a diff. */
export interface Row {
  /** As a diff has it: "+", "-" or " ", and "@" for what is left out before the
   * next piece, "\\" for a word of git's about the line above. */
  sign: "+" | "-" | " " | "@" | "\\"
  text: string
  /** Where it is: in the file as it is now, or for "-" as it was. 0 for no line. */
  at: number
}

/** As many lines are put on the page at once, and as many get their colours at once. */
export const most = 150

/** More of one line than this nobody reads, and it holds up the page. */
const longest = 4000

const shown = (text: string) => {
  const line = plain(text.endsWith("\r") ? text.slice(0, -1) : text)
  return line.length > longest ? `${line.slice(0, longest)}…` : line
}

const split = (text: string) => {
  const lines = text.split("\n")
  if (lines.at(-1) === "") lines.pop()
  return lines
}

/** The lines of a unified diff with their numbers. */
export function rowsOf(diff: string): Row[] {
  const rows: Row[] = []
  let now = 1
  let was = 1
  for (const line of split(diff)) {
    const piece = /^@@+ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@+ ?(.*)$/.exec(line)
    const sign = line.charAt(0)
    const text = shown(line.slice(1))
    if (piece) {
      was = Number(piece[1])
      now = Number(piece[2])
      // At the beginning nothing is left out.
      if (rows.length > 0 || now > 1) rows.push({ sign: "@", text: shown(piece[3]!), at: 0 })
    } else if (sign === "+") rows.push({ sign, text, at: now++ })
    else if (sign === "-") rows.push({ sign, text, at: was++ })
    else if (sign === "\\") rows.push({ sign, text: text.trim(), at: 0 })
    else {
      rows.push({ sign: " ", text, at: now++ })
      was++
    }
  }
  return rows
}

/** The lines of a whole file. */
export const linesOf = (text: string): Row[] =>
  split(text).map((line, i) => ({ sign: " ", text: shown(line), at: i + 1 }))

/** Files by the directory they are in, each directory before those below it. */
export function byDirectory<T extends { path: string }>(files: T[]) {
  const groups = Map.groupBy(files, ({ path }) => path.slice(0, path.lastIndexOf("/") + 1))
  return [...groups]
    .map(([directory, within]) => ({ directory, files: within }))
    .toSorted((a, b) => (a.directory < b.directory ? -1 : 1))
}

/** What a mode lets one do, as `chmod` takes it. */
export const permissions = (mode: number) => (mode & 0o777).toString(8).padStart(3, "0")
