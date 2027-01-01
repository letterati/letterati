import type { Marked, Place } from "./marks"

/** From where to where something stands in a text. */
type Part = [from: number, to: number]

/** The blocks of code in what the user wrote, each with the backticks over and below it. One
 * that does not end is none, or with `open` goes as far as the text. */
function fenced(text: string, open = false) {
  const all: Part[] = []
  let at = 0
  let fence: { from: number; ticks: number } | undefined
  for (const line of text.split("\n")) {
    const end = at + line.length
    const ticks = /^\s*(`{3,})[^`]*$/.exec(line)?.[1]!.length ?? 0
    if (!fence && ticks) fence = { from: at, ticks }
    else if (fence && ticks >= fence.ticks && /^[\s`]*$/.test(line)) {
      all.push([fence.from, end])
      fence = undefined
    }
    at = end + 1
  }
  if (fence && open) all.push([fence.from, text.length])
  return all
}

/** What stands between backticks within a line, with these: some, and as many again. */
const ticked = /(?<!`)(`+)(?!`)[^\n]*?[^`\n]\1(?!`)/g

const blank = (text: string) => text.replaceAll(/[^\n]/g, " ")

/** The user's words without code, as long as they were. With `open` the words go on, and a block
 * of code that has begun is one. */
export function uncoded(text: string, open = false) {
  let out = ""
  let at = 0
  for (const [from, to] of fenced(text, open)) {
    out += text.slice(at, from) + blank(text.slice(from, to))
    at = to
  }
  return (out + text.slice(at)).replaceAll(ticked, blank)
}

/** They without what they quote, too: an @ there was written by somebody else, as one in code is
 * a sign of that. */
export const spoken = (text: string, open = false) =>
  uncoded(text, open).replaceAll(/^>(?: .*)?$/gm, blank)

/** Some lines that the user wrote, a block of code, or one line that begins with a sign: of a
 * quote, or of an item of a list. */
export interface Lines {
  text: string
  /** Where the text begins in all of it. */
  at: number
  /** The sign with the spaces around it, which the text is without. */
  sign?: string
  quoted?: boolean
  code?: boolean
}

/** What the user wrote, divided so that each line with a sign and each block of code can be
 * set by itself. Nothing is taken out, neither the signs nor an empty line: what they typed is
 * what they see, and these signs alone are read in it, for how the line looks. */
export function signed(text: string) {
  const all: Lines[] = []
  const blocks = fenced(text)
  let at = 0
  for (const line of text.split("\n")) {
    const from = at
    at += line.length + 1
    const block = blocks.find(([start, end]) => start <= from && from <= end)
    if (block) {
      if (block[0] === from) all.push({ text: text.slice(...block), at: from, code: true })
      continue
    }
    const sign = /^(?:>(?: |$)|\s*(?:[-*+]|\d{1,3}[.)])\s+(?=\S))/.exec(line)?.[0]
    const last = all.at(-1)
    if (sign)
      all.push({
        sign,
        text: line.slice(sign.length),
        at: from + sign.length,
        quoted: sign.startsWith(">"),
      })
    else if (last && !last.sign && !last.code) last.text += `\n${line}`
    else all.push({ text: line, at: from })
  }
  return all
}

/** A piece of a line: code, a name that the message is for, a file, or anything else. */
export interface Piece {
  text: string
  is?: "code" | "name" | "file"
  file?: Place
}

/** What stands in some lines, in order, given what is marked in all that was written. */
export function pieces({ text, at }: Pick<Lines, "text" | "at">, marked: Marked[]) {
  const found: (Omit<Piece, "text"> & Pick<Marked, "from" | "to">)[] = [
    ...[...text.matchAll(ticked)].map((m) => ({
      from: m.index,
      to: m.index + m[0].length,
      is: "code" as const,
    })),
    ...marked.map(({ from, to, file }) => ({
      from: from - at,
      to: to - at,
      ...(file ? { is: "file" as const, file } : { is: "name" as const }),
    })),
  ].toSorted((a, b) => a.from - b.from)
  const all: Piece[] = []
  let done = 0
  for (const { from, to, ...what } of found) {
    if (from < done || to > text.length) continue
    if (from > done) all.push({ text: text.slice(done, from) })
    all.push({ text: text.slice(from, to), ...what })
    done = to
  }
  if (done < text.length) all.push({ text: text.slice(done) })
  return all
}

/** What another line brings in a quote or a list, in place of what stands from `from` to `to`:
 * the next sign, or nothing where the sign at hand has nothing behind it, which ends the quote
 * or the list. Nothing where a new line is only that. */
export function goesOn(text: string, start: number, end: number) {
  const from = text.lastIndexOf("\n", start - 1) + 1
  const to = text.includes("\n", end) ? text.indexOf("\n", end) : text.length
  const [sign, before = "", number, behind = ""] =
    /^(?:>(?: |$)|\s*[-*+]\s+|(\s*)(\d{1,3})([.)]\s+))/.exec(text.slice(from, to)) ?? []
  if (sign === undefined || start < from + sign.length) return undefined
  if (fenced(text.slice(0, start), true).some(([, last]) => last === start)) return undefined
  if (start === end && !text.slice(from + sign.length, to).trim()) return { from, to, put: "" }
  const next = number
    ? `${before}${Number(number) + 1}${behind}`
    : sign.startsWith(">")
      ? "> "
      : sign
  return { from: start, to: end, put: `\n${next}` }
}
