import { named, type Person } from "./mention"
import { setCameBack, setWords } from "./words"

/** A passage of what was said, as the user quotes it among their own words. It is text like
 * theirs, which they can change, and whoever reads it knows the sign. */
export const quoting = (passage: string) =>
  passage
    .replaceAll(/\r\n?/g, "\n")
    .trim()
    .replaceAll(/\n\s*\n/g, "\n\n")
    .split("\n")
    .map((line) => `> ${line}`.trimEnd())
    .join("\n")

/** Puts a passage below the words that are not sent yet, with a place for what there is to
 * say to it. `by` said it, if they can be named: where several are, it would otherwise go
 * to somebody else. */
export function addQuote(draft: string, passage: string, by?: Person, people: Person[] = []) {
  setCameBack(draft, undefined)
  setWords(draft, (now) => {
    const { all, to } = named(now, people)
    const name = by && !all && !to.includes(by) ? `@${by.name} ` : ""
    return `${[now.trimEnd(), quoting(passage)].filter(Boolean).join("\n\n")}\n\n${name}`
  })
}
