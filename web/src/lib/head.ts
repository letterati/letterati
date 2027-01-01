import { plain } from "./plain"

export type Value = string | number | boolean | null | Value[] | { [name: string]: Value }
export type Facts = { [name: string]: Value }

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

/** What stands between the tags that a model is shown around what Letterati did not write
 * (internal/prompt/tags.go). Of a text that came cut, the second may be missing. */
export function untagged(text: string) {
  const tag = /^<((?:message|file|output|result)-[a-z2-7]{4})>\n/.exec(text)
  if (!tag) return text
  const [before, name] = tag
  const end = `\n</${name}>`
  return text.slice(before.length, text.endsWith(end) ? -end.length : undefined)
}

/** What an agent was told, taken apart: the line at its head, what Letterati tells of in
 * the line below that, and the words. Without a head nothing but words is there, as in
 * what was told before there were any. */
export function headed(text: string): { head?: Facts; told?: Facts; words: string } {
  const [first = "", rest = ""] = cut(text)
  const head = facts(first)
  if (!head || !("event" in head || "from" in head)) return { words: text }
  // Below any other head are the words of somebody, whatever they look like.
  if (head.from !== "Letterati") return { head, words: untagged(rest) }
  const [second = "", words = ""] = cut(rest)
  const told = facts(second)
  return told ? { head, told, words } : { head, words: rest }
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

/** How it begins, for a line that opens it: who or what, and then the facts or
 * the words. */
export function brief(text: string) {
  const { head, told, words } = headed(text)
  if (!head) return plain(text)
  const { event, from, by, name } = head
  // That Letterati tells of an event goes without saying.
  const who = [event, from === "guest" ? (name ?? from) : event && told ? by : (from ?? by)]
    .filter(Boolean)
    .map(String)
  return plain(`${who.join(" · ")}: ${told ? inline(told) : words.trim() || inline(head)}`)
}
