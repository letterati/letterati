import type { CodingContext } from "@rpc/letterati/v1/coding_agents_pb"

/** A number of tokens as one says it: 950, 12.3k, 186k, 1M. */
export function short(tokens: number) {
  if (tokens < 1000) return `${tokens}`
  // What rounds up to a thousand of them is one of the next.
  const [unit, sign] = tokens < 999_500 ? [1000, "k"] : [1_000_000, "M"]
  const many = tokens / unit
  return `${Number(many.toFixed(many < 99.95 ? 1 : 0))}${sign}`
}

/** How long a conversation is, and how much of it is left until it is made shorter, or
 * until the model takes no more, where nobody knows when that is done. */
export function lengthOf(context: Pick<CodingContext, "tokens" | "window" | "limit">) {
  const tokens = Number(context.tokens)
  const window = Number(context.window)
  const limit = Number(context.limit)
  const end = limit || window
  return {
    tokens,
    window,
    limit,
    left: Math.max(end - tokens, 0),
    near: end > 0 && tokens >= end * 0.8,
  }
}
