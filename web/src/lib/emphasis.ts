/** Joins two characters, and is none of them: not to be seen, neither a space
 * nor a punctuation mark. */
const joiner = "\u2060"

const cjk = "\\p{sc=Han}\\p{sc=Hiragana}\\p{sc=Katakana}\\p{sc=Hangul}"
/** Of the marks a text in Chinese has, those that are not in ASCII. */
const wide = "[\u3001-\u303f\uff01-\uff0f\uff1a-\uff20\uff3b-\uff40\uff5b-\uff65‘’“”…—·]"
const any = "(?![*\\\\])[\\p{P}\\p{S}]"

// What costs least comes first, or a long row of asterisks would be gone through
// again at each of them.
const inner = [
  // **中文。**后面
  new RegExp(`(?<=${wide})(?=\\*+[^\\s*])|(?<=${any})(?=\\*+[${cjk}])`, "gu"),
  // 前面**“中文”**
  new RegExp(`(?=${wide})(?<=[^\\s*\\\\]\\*+)|(?=${any})(?<=[${cjk}]\\*+)`, "gu"),
]

/** Markdown takes asterisks between a punctuation mark and a letter for the
 * beginning of something, or for its end, by which of the two is outside. That
 * goes by the space there is around words, and Chinese has none: 。** before a
 * character ends nothing. With a character that is no mark in between, it can
 * be either. Code gets some of them too, so all are taken out once the text is
 * understood. */
export const eased = (text: string) => inner.reduce((t, place) => t.replace(place, joiner), text)

/** Takes them out of all that was made of the text. */
export function whole<T>(made: T): T {
  if (typeof made === "string") return made.replaceAll(joiner, "") as T
  if (Array.isArray(made)) return made.map(whole) as T
  if (made && typeof made === "object")
    return Object.fromEntries(Object.entries(made).map(([key, value]) => [key, whole(value)])) as T
  return made
}
