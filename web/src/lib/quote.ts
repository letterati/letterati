import type { Quote as Told } from "@rpc/letterati/v1/conversations_pb"

import { setWords, useWords } from "./words"

/** A line of a file that one speaks of. */
export type Quote = Pick<Told, "path" | "line" | "text" | "removed">

export function readQuote(kept: string): Quote | undefined {
  try {
    return quoteOf(JSON.parse(kept))
  } catch {
    return undefined
  }
}

/** It, if that is one. */
export function quoteOf(found: unknown): Quote | undefined {
  const { path, line, text, removed } = (found ?? {}) as Partial<Quote>
  return typeof path === "string" && typeof line === "number" && typeof text === "string"
    ? { path, line, text, removed: removed === true }
    : undefined
}

const keptAs = (draft: string) => `${draft}/quote`

/** The one that goes along with words that are not sent yet. It is kept with them. */
export function useQuote(draft: string) {
  const kept = useWords(keptAs(draft))
  return kept ? readQuote(kept) : undefined
}

export const setQuote = (draft: string, quote?: Quote) =>
  setWords(keptAs(draft), quote ? JSON.stringify(quote) : "")

/** Puts back one whose words came back, unless another was chosen meanwhile. */
export const putBackQuote = (draft: string, quote: Quote) =>
  setWords(keptAs(draft), (now) => now || JSON.stringify(quote))
