import { shared } from "./preference"
import { customEmoji, customTag } from "./stickers"

/** The form in which two are compared, and in which one is sent: a platform may leave out
 * the selectors that Unicode writes, and it is the same emoji; a custom one is known by its
 * id alone, whatever it is said to stand for. */
export function bare(emoji: string) {
  const custom = customEmoji(emoji)
  return custom ? customTag(custom.id) : emoji.replaceAll("\ufe0f", "")
}

export const sameEmoji = (a: string, b: string) => bare(a) === bare(b)
export const hasEmoji = (all: string[], emoji: string) => all.some((e) => sameEmoji(e, emoji))

/** It with what asks for its picture in colour. Without that a browser may draw one that
 * was a plain sign first, such as a heart, in black. */
export const inColour = (emoji: string) =>
  emoji.replaceAll(/\p{Extended_Pictographic}(?!\ufe0f)/gu, (sign) =>
    /\p{Emoji_Presentation}/u.test(sign) ? sign : `${sign}\ufe0f`,
  )

/** More than are shown: a custom one is only there where an agent has it. */
const most = 32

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
