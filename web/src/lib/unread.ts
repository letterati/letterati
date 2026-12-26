import type { Line } from "./lines"

/** What others said. All else that is in a conversation is never unread. */
export const isNews = ({ own, event }: Pick<Line, "own" | "event">) =>
  !own && event?.body.case === "message"

const news = (lines: Line[]) => lines.filter(isNews)

/** Whether what is unread is among the lines. */
export const hasUnread = (lines: Line[], unread: number) => news(lines).length >= unread

/** The first message the user has not read, by its event, when this many are unread.
 * If it is not there, the oldest there is stands for it. */
export function firstUnread(lines: Line[], unread: number) {
  if (unread === 0) return undefined
  const all = news(lines)
  return (all.at(-unread) ?? all[0])?.event!.id
}

interface Box {
  top: number
  bottom: number
}

/** Whether as much of something is within what one sees as counts as having it before
 * one: half of it, or what fills half of the place there is. */
export const isShown = (it: Box, seen: Box) =>
  Math.min(it.bottom, seen.bottom) - Math.max(it.top, seen.top) >=
    Math.min(it.bottom - it.top, seen.bottom - seen.top) / 2 &&
  Math.min(it.bottom, seen.bottom) > Math.max(it.top, seen.top)
