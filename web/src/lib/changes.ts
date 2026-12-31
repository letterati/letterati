import { type TextPiece, TextPiece_Kind as Kind } from "@rpc/letterati/v1/agents_pb"

import { plain } from "./plain"

type Piece = Pick<TextPiece, "kind" | "text">

/** The later of two texts, of what the core tells of both. */
export const textOf = (pieces: Piece[]) =>
  pieces
    .filter(({ kind }) => kind !== Kind.REMOVED)
    .map(({ text }) => text)
    .join("")

/** By what one knows a text in Markdown again: the first line that is no heading, and
 * without the signs it begins with. */
export function gist(text: string) {
  const lines = plain(text)
    .split("\n")
    .map((line) => line.trim())
    .filter((line) => /[\p{L}\p{N}]/u.test(line))
  const line = lines.find((one) => !one.startsWith("#")) ?? lines[0] ?? ""
  // Of a table it is the first row.
  if (line.startsWith("|"))
    return line
      .split("|")
      .filter((cell) => cell.trim())
      .join("·")
  return line.replace(/^(?:#+|[-*+>]|\d+[.)])\s+/, "").replaceAll("**", "")
}

/** By what one knows a change again: what is gone or came first, and what took its place. */
export function glimpse(pieces: Piece[]): { was: string; now: string } {
  const at = pieces.findIndex(({ kind }) => kind !== Kind.UNSPECIFIED)
  const [one, next] = [pieces[at], pieces[at + 1]]
  if (one?.kind === Kind.REMOVED)
    return { was: gist(one.text), now: next?.kind === Kind.ADDED ? gist(next.text) : "" }
  return { was: "", now: gist(one?.text ?? "") }
}
