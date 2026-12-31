import { type MarkdownToJSX, RuleType } from "markdown-to-jsx/react"

type Node = MarkdownToJSX.ASTNode

const page = /^(?:https?:\/\/[^/?#\s]+)?\/rooms\/([0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12})$/i

/** The room whose page has that address, whatever the domain: Letterati may have moved
 * since the link was written, or be reached in more than one way. Another Letterati has
 * such addresses, too, so it is one of the user's only once a room of that id is found. */
export const roomAt = (address?: string | null) => page.exec(address ?? "")?.[1]?.toLowerCase()

/** A room to be shown by itself, or what stands before, between and after those. */
export type Piece = { room: string } | { words: Node[] }

const linked = (node?: Node) => (node?.type === RuleType.link ? roomAt(node.target) : undefined)
const blank = (node: Node) => node.type === RuleType.text && !node.text.trim()
const stop = (node: Node) => node.type === RuleType.text && /^\s*[.。]?\s*$/.test(node.text)
/** What can stand without the link that follows it. After any other word the link is a
 * part of the sentence, which would lack it. */
const whole = /(?:[.。!！?？:：…~～]["'”’」』）)]*|\p{Extended_Pictographic}\ufe0f?)\s*$/u

/** The lines of a paragraph, each with what ends it. */
function lines(nodes: Node[]) {
  const all: { of: Node[]; end?: Node }[] = [{ of: [] }]
  const next = (end: Node) => {
    all.at(-1)!.end = end
    all.push({ of: [] })
  }
  for (const node of nodes) {
    if (node.type === RuleType.breakLine) next(node)
    else if (node.type !== RuleType.text) all.at(-1)!.of.push(node)
    else
      for (const [i, text] of node.text.split("\n").entries()) {
        if (i > 0) next({ type: RuleType.text, text: "\n" })
        if (text) all.at(-1)!.of.push({ type: RuleType.text, text })
      }
  }
  return all
}

/** The rooms that a paragraph may show by themselves. */
export const roomsIn = (nodes: Node[]) => nodes.flatMap((node) => linked(node) ?? [])

/** Takes out of a paragraph the links to rooms that have a line to themselves and, where
 * the message ends with it, one behind a whole sentence. The others stay among the words. */
export function pieces(nodes: Node[], ends: boolean, found: (room: string) => boolean) {
  const made: Piece[] = []
  let words: Node[] = []
  const shown = (room: string) => {
    if (words.some((node) => !blank(node))) made.push({ words })
    words = []
    made.push({ room })
  }
  const all = lines(nodes)
  for (const [i, { of, end }] of all.entries()) {
    const said = of.filter((node) => !blank(node))
    const alone = said.length === 1 ? linked(said[0]) : undefined
    if (alone && found(alone)) {
      shown(alone)
      continue
    }
    const at = of.findLastIndex((node) => !stop(node))
    const last = ends && i === all.length - 1 ? linked(of[at]) : undefined
    const before = of[at - 1]
    if (last && found(last) && before?.type === RuleType.text && whole.test(before.text)) {
      words.push(...of.slice(0, at))
      shown(last)
      continue
    }
    words.push(...of, ...(end ? [end] : []))
  }
  if (words.some((node) => !blank(node))) made.push({ words })
  // A line break before a room would leave an empty line there.
  return made.map((one) =>
    "words" in one
      ? { words: one.words.slice(0, one.words.findLastIndex((node) => !blank(node)) + 1) }
      : one,
  )
}
