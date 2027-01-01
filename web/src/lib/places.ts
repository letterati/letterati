import { m } from "@/paraglide/messages"
import { locales } from "@/paraglide/runtime"

import { uncoded } from "./marked-lines"
import { counted, type Mark, type Place, placeOf } from "./marks"
import type { Quote } from "./quote"
import { addQuote } from "./quoting"
import { setWords, useWords } from "./words"

/** What stands for it in the text. All of a file is chosen after an @. */
const wordsOf = ({ path, line }: Place) => (line ? `${path}:${line}` : `@${path}`)

/** How it may be written: the number of a line that was removed counts in an older file, and
 * that is said behind it, in the language the page was in then. */
const forms = (place: Place) =>
  place.removed
    ? locales.map((locale) => m.line_removed({ place: wordsOf(place) }, { locale }))
    : [wordsOf(place)]

/** Where the words of these places stand in what the user wrote. One whose words were changed
 * is no place any more, and neither is one in code. */
export function pointed(written: string, places: Place[]): Mark[] {
  const text = uncoded(written)
  const found: (Mark & { to: number })[] = []
  const all = places
    .flatMap((file) => forms(file).map((form) => ({ file, form, words: wordsOf(file) })))
    // The words of one may begin another.
    .toSorted((a, b) => b.form.length - a.form.length)
  for (const { file, form, words } of all)
    for (let from = text.indexOf(form); from >= 0; from = text.indexOf(form, from + 1)) {
      const to = from + form.length
      const start = from + form.indexOf(words)
      const end = start + words.length
      // It may be a part of another path, or of a longer number.
      if (/[\w./\\-]/.test(text.charAt(start - 1)) || /^(?:[\w/-]|\.\w)/.test(text.slice(end)))
        continue
      if (found.some((one) => one.start < to && from < one.to)) continue
      found.push({ start, end, to, file })
    }
  return counted(
    written,
    found
      .toSorted((a, b) => a.start - b.start)
      .map(({ start, end, file }) => ({ start, end, file })),
  )
}

const keptAs = (draft: string) => `${draft}/places`

export function readPlaces(kept: string): Place[] {
  try {
    const all = JSON.parse(kept || "[]") as unknown
    return Array.isArray(all) ? all.flatMap((one) => placeOf(one) ?? []) : []
  } catch {
    return []
  }
}

/** The places among the words that are not sent yet. They are kept with them. */
export const usePlaces = (draft: string) => readPlaces(useWords(keptAs(draft)))

export const addPlaces = (draft: string, more: Place[]) =>
  setWords(keptAs(draft), (now) => {
    const all = new Map([...readPlaces(now), ...more].map((one) => [JSON.stringify(one), one]))
    return all.size > 0 ? JSON.stringify([...all.values()]) : ""
  })

export const clearPlaces = (draft: string) => setWords(keptAs(draft), "")

/** Quotes a line of a file below the words that are not sent yet: where it is, and what it
 * says. */
export function addLine(draft: string, { path, line, text, removed }: Quote) {
  const place = { path, line, removed }
  const longest = Math.max(0, ...[...text.matchAll(/`+/g)].map(([ticks]) => ticks.length))
  const ticks = "`".repeat(longest + 1)
  const space = /^`|`$/.test(text) ? " " : ""
  addQuote(
    draft,
    [forms(place)[0], text && `${ticks}${space}${text}${space}${ticks}`].filter(Boolean).join("\n"),
  )
  addPlaces(draft, [place])
}
