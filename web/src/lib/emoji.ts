import { shared } from "./preference"

/** The form in which two are compared: a platform may leave out the selectors that
 * Unicode writes, and it is the same emoji. */
const bare = (emoji: string) => emoji.replaceAll("\ufe0f", "")

export const sameEmoji = (a: string, b: string) => bare(a) === bare(b)
export const hasEmoji = (all: string[], emoji: string) => all.some((e) => sameEmoji(e, emoji))

/** It with what asks for its picture in colour. Without that a browser may draw one that
 * was a plain sign first, such as a heart, in black. */
export const inColour = (emoji: string) =>
  emoji.replaceAll(/\p{Extended_Pictographic}(?!\ufe0f)/gu, (sign) =>
    /\p{Emoji_Presentation}/u.test(sign) ? sign : `${sign}\ufe0f`,
  )

/** Two rows of them are shown, however wide a row is. */
const most = 16

/** Those the user put on messages in this browser, the last one first. */
const recent = shared("letterati.recent-emoji", (kept): string[] => {
  try {
    const found = JSON.parse(kept ?? "[]") as unknown
    return Array.isArray(found) ? found.filter((e) => typeof e === "string") : []
  } catch {
    return []
  }
})
export const recentEmoji = recent.get
export const usedEmoji = (emoji: string) =>
  recent.change((all) => [emoji, ...all.filter((e) => !sameEmoji(e, emoji))].slice(0, most))
