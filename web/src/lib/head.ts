import { plain } from "./plain"

export type Value = string | number | boolean | null | Value[] | { [name: string]: Value }
export type Facts = { [name: string]: Value }

/** What stands within a message or an event beside its words: a quote, what was forwarded,
 * or a file. */
export interface Part {
  tag: "quote" | "forwarded" | "file"
  of: Facts
  parts: Part[]
  words: string
}

/** What an agent was told at once. */
export interface Told {
  /** Missing where there was a line of JSON in its place, as in what was told before there
   * were tags. */
  tag?: "message" | "event"
  /** What its tag says, or that line. */
  head: Facts
  /** What Letterati tells of it in the line below. */
  facts?: Facts
  parts: Part[]
  words: string
}

function facts(line: string): Facts | undefined {
  if (!line.startsWith("{")) return
  try {
    return JSON.parse(line) as Facts
  } catch {
    // It is no such line, or it came cut.
  }
}

const cut = (text: string) => {
  const end = text.indexOf("\n")
  return end < 0 ? [text, ""] : [text.slice(0, end), text.slice(end + 1)]
}

/** As internal/prompt/tags.go writes them: each has all its attributes, and the values of
 * these have no character that could end them. */
const attributes = `(?: [a-z_]+="[^"<>\\n]*")*`
const shell = new RegExp(`^<(message|event)(${attributes})>\\n`)
const inner = new RegExp(`^<(quote|forwarded|file)(${attributes})(/?)>`)

const entities: { [name: string]: string } = { amp: "&", lt: "<", gt: ">", quot: '"' }

const attributesIn = (text: string): Facts =>
  Object.fromEntries(
    [...text.matchAll(/ ([a-z_]+)="([^"]*)"/g)].map(([, name = "", value = ""]) => [
      name,
      value === "true" ||
        value.replace(/&(?:#(\d+)|([a-z]+));/g, (all, code?: string, known = "") =>
          code ? String.fromCodePoint(Number(code)) : (entities[known] ?? all),
        ),
    ]),
  )

/** What looks like one of the tags in what somebody wrote has a backslash more before it. */
const guarded = (() => {
  const gap = String.raw`[\s\p{Z}\p{Cf}]*`
  const names = ["message", "event", "quote", "forwarded", "file"]
    .map((name) => [...name].join(String.raw`\p{Cf}*`))
    .join("|")
  return new RegExp(
    String.raw`\\(?=[<＜﹤]${gap}(?:[/／]${gap})?(?:${names})\p{Cf}*(?:[^\p{L}\p{N}_.:\-]|$))`,
    "giu",
  )
})()

const written = (text: string) => text.replace(guarded, "")

/** Takes the quotes, the files and what was forwarded from before the words. */
function parted(text: string): { parts: Part[]; words: string } {
  const parts: Part[] = []
  for (let rest = text; ;) {
    const [all, tag, of = "", closed] = inner.exec(rest) ?? []
    if (!all) return { parts, words: written(rest) }
    let after = rest.slice(all.length)
    let within = ""
    if (!closed) {
      // One that somebody wrote within it has a backslash before it. What was cut has none.
      const end = new RegExp(`(?<!\\\\)</${tag}>`).exec(after)
      within = after.slice(0, end?.index)
      after = end ? after.slice(end.index + end[0].length) : ""
    }
    parts.push({
      tag: tag as Part["tag"],
      of: attributesIn(of),
      ...parted(within.replace(/^\n/, "").replace(/\n$/, "")),
    })
    rest = after.replace(/^\n/, "")
  }
}

/** What an agent was told, taken apart; nothing of it where it is only words. Of a longer
 * text there may be no more than the beginning. */
export function headed(text: string): Told[] {
  const all: Told[] = []
  for (let rest = text; rest;) {
    const [first, tag, of = ""] = shell.exec(rest) ?? []
    if (!first) return all.length > 0 ? [] : before(text)
    const from = first.length - 1
    const end = rest.indexOf(`\n</${tag}>`, from)
    let within = rest.slice(from, end < 0 ? undefined : end).slice(1)
    let known: Facts | undefined
    if (tag === "event") {
      const [line = "", below = ""] = cut(within)
      if ((known = facts(line))) within = below
    }
    all.push({
      tag: tag as Told["tag"],
      head: attributesIn(of),
      ...(known && { facts: known }),
      ...parted(within),
    })
    if (end < 0) return all
    rest = rest.slice(end + `\n</${tag}>`.length)
    if (rest && !rest.startsWith("\n")) return []
    rest = rest.slice(1)
  }
  return all
}

/** The same of what was told before there were tags. */
function before(text: string): Told[] {
  const [first = "", rest = ""] = cut(text)
  const head = facts(first)
  if (!head || !("event" in head || "from" in head)) return []
  // Below any other head are the words of somebody, whatever they look like.
  if (head.from !== "Letterati") return [{ head, parts: [], words: rest }]
  const [second = "", words = ""] = cut(rest)
  const known = facts(second)
  return [{ head, parts: [], ...(known ? { facts: known, words } : { words: rest }) }]
}

/** A value in one line. */
export const inline = (value: Value): string =>
  Array.isArray(value)
    ? value.map(inline).join(", ")
    : value !== null && typeof value === "object"
      ? Object.entries(value)
          .map(([name, one]) => `${name}: ${inline(one)}`)
          .join(", ")
      : String(value)

/** A file is spoken of by its name, and not by what is in it. */
const wordsOf = (parts: Part[]): string =>
  parts
    .map((p) => (p.tag !== "file" && p.words.trim()) || wordsOf(p.parts) || inline(p.of))
    .join(" ")

/** How it begins, for a line that opens it: who or what, and then the words, or what there
 * is beside them. */
export function brief(text: string) {
  const [told] = headed(text)
  if (!told) return plain(text)
  const { head, facts: known, parts, words } = told
  const { from, by } = head
  const event = told.tag ? head.type : head.event
  const named = (who?: Value, of = head) => (who === "guest" ? (of.name ?? who) : who)
  // That Letterati tells of an event goes without saying.
  const who = [
    event,
    event && from === "Letterati" ? named(by) : named(from ?? by),
    ...(words ? [] : parts.map(({ tag, of }) => tag === "forwarded" && named(of.from, of))),
  ]
    .filter(Boolean)
    .map(String)
  const rest =
    known && from === "Letterati" ? `${inline(known)} ${wordsOf(parts)}`.trim() : words.trim()
  return plain(`${who.join(" · ")}: ${rest || wordsOf(parts) || inline(known ?? head)}`)
}

/** What stands beside the words as values by their names, of which one has several where
 * there are several. */
export function beside(parts: Part[]): Facts {
  const all: Facts = {}
  for (const { tag, of, parts: within, words } of parts) {
    const one = { ...of, ...beside(within), ...(words && { text: words }) }
    const had = all[tag]
    all[tag] = had === undefined ? one : Array.isArray(had) ? [...had, one] : [had, one]
  }
  return all
}
