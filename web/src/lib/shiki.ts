import { letteratiDay as theme } from "@letterati/shadcn/shiki"
import { tokens } from "@letterati/tokens"
import { createJavaScriptRegexEngine } from "@shikijs/engine-javascript"
import {
  codeToTokensBase,
  createShikiPrimitive,
  getLastGrammarState,
  type LanguageRegistration,
} from "@shikijs/primitive"

import { most, type Row } from "./diff"

/** Some characters of a line that look the same. */
export interface Piece {
  text: string
  look?: string
}

/** A line of code. A block has only those with a sign of " ". */
export type Written = Pick<Row, "sign" | "text">

// The usual engine is WebAssembly, which the core's policy does not allow.
const shiki = createShikiPrimitive({
  themes: [theme],
  langs: [],
  engine: createJavaScriptRegexEngine({ forgiving: true }),
})

type State = ReturnType<typeof getLastGrammarState> | undefined

/** Code is read in the colours of the day, and each stands for a class, which has
 * the right one by day and by night. What is ink has none. */
const looks = new Map<string, string>(
  (
    [
      ["code-keyword", "font-bold text-code-keyword"],
      ["code-value", "text-code-value"],
      ["ink-soft", "text-muted-foreground"],
      ["added", "text-added"],
      ["removed", "text-removed"],
    ] as const
  ).map(([name, look]) => [tokens.color[name].day, look]),
)

/** A longer line was written by a program. It stays plain, or it alone would hold
 * up the page. */
const widest = 1000

function read(lines: string[], lang: string, grammarState?: State) {
  const all = codeToTokensBase(shiki, lines.join("\n"), {
    lang,
    theme: theme.name,
    grammarState,
    tokenizeMaxLineLength: widest,
  })
  const pieces = all.map((line) => {
    const row: Piece[] = []
    for (const { content: text, color } of line) {
      const look = looks.get(color?.toLowerCase() ?? "")
      const before = row.at(-1)
      // Of a space nobody sees which colour it has.
      if (before && (before.look === look || !text.trim())) before.text += text
      else row.push({ text, look })
    }
    return row
  })
  return { pieces, state: getLastGrammarState(shiki, all) }
}

/** The rows in their colours, in parts of `most`. A diff has the lines of
 * two files, and each is read as its own: what a comment that was taken out began is
 * not to go on in what is there now. */
export function coloured(rows: Written[], grammars: LanguageRegistration[]) {
  shiki.loadLanguageSync(...grammars)
  const lang = grammars.at(-1)!.name
  const files = rows.some(({ sign }) => sign === "-") ? ["+", "-"] : ["-"]
  let states = new Map<string, State>()
  const parts: Piece[][][] = []
  for (let from = 0; from < rows.length; from += most) {
    const part = rows.slice(from, from + most)
    const all: Piece[][] = part.map(() => [])
    let start = 0
    const readTo = (end: number) => {
      // Without the lines of the other one. The file as it is now comes last, and
      // what both have is as it stands there.
      for (const other of files) {
        const own: number[] = []
        for (let i = start; i < end; i++)
          if (part[i]!.sign !== other && part[i]!.sign !== "\\") own.push(i)
        if (own.length === 0) continue
        const { pieces, state } = read(
          own.map((i) => part[i]!.text),
          lang,
          states.get(other),
        )
        states.set(other, state)
        own.forEach((i, n) => (all[i] = pieces[n] ?? []))
      }
      start = end
    }
    part.forEach(({ sign }, i) => {
      if (sign !== "@") return
      readTo(i)
      start = i + 1
      // What is left out in between may have ended or begun anything.
      states = new Map()
    })
    readTo(part.length)
    parts.push(all)
  }
  return parts
}
