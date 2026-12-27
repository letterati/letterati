import { m } from "@/paraglide/messages"
import type { File as Told, Sticker as ToldSticker } from "@rpc/letterati/v1/conversations_pb"

/** As much of a file as it takes to show it as a sticker or a custom emoji. */
export interface Stuck {
  id: string
  /** There is a still picture of one that moves. */
  small: boolean
  sticker?: Pick<ToldSticker, "format" | "emoji" | "emojiId" | "name">
}

/** A sticker in one word, with the emoji it stands for where that is known. */
export const stickerWord = (emoji = "") => (emoji ? m.sticker_of({ emoji }) : m.sticker())

/** What a file is called where only its name stands. */
export const fileWord = ({ name, sticker }: Pick<Told, "name"> & Pick<Stuck, "sticker">) =>
  sticker ? stickerWord(sticker.emoji) : name

/** A custom emoji in a text, as Letterati writes it: by its id on the platform it is from,
 * around the emoji that it stands for, or by the name an agent has for it. What people
 * write themselves that looks like one is broken up before it comes here. */
const tag = /<emoji(?: id="([\w-]{1,64})")?>([^<>]*)<\/emoji>/g

/** One that a text is cut off within. */
const cutTag = /<(?:e|em|emo|emoj|emoji(?![^]*<\/emoji>)[^]*)?…?$/

/** A custom emoji within words. */
export interface Tagged {
  /** Its picture, where there is one. */
  file?: Stuck
  /** What it stands for, or else what it is called. */
  text: string
}

function tagged([, id, text = ""]: RegExpMatchArray, pictures: Stuck[]): Tagged {
  const name = text.trim()
  const file = pictures.find(({ sticker }) =>
    id ? sticker?.emojiId === id : !!sticker?.emojiId && sticker.name === name,
  )
  return { file, text: (!id && file?.sticker?.emoji) || name }
}

/** A text in pieces: its words, and the custom emoji between them. */
export function pieces(text: string, pictures: Stuck[] = []): (string | Tagged)[] {
  const all: (string | Tagged)[] = []
  let from = 0
  for (const found of text.matchAll(tag)) {
    if (found.index > from) all.push(text.slice(from, found.index))
    all.push(tagged(found, pictures))
    from = found.index + found[0].length
  }
  if (from < text.length) all.push(text.slice(from))
  return all
}

/** A text with nothing but what its custom emoji stand for. */
export const untagged = (text: string, pictures: Stuck[] = []) =>
  pieces(text, pictures)
    .map((one) => (typeof one === "string" ? one : one.text))
    .join("")

/** The beginning of a longer text, without a custom emoji of which only a part is there. */
export const uncut = (text: string) => text.replace(cutTag, "")

/** The characters of a text, with each custom emoji for one of them. */
export const characters = (text: string) => text.match(new RegExp(`${tag.source}|[^]`, "gu")) ?? []

/** A custom emoji that somebody put on a message; nothing when it is one of Unicode's. */
export function customEmoji(emoji: string) {
  const [, id, standsFor = ""] = new RegExp(`^${tag.source}$`).exec(emoji) ?? []
  return id ? { id, standsFor } : undefined
}

export const customTag = (id: string) => `<emoji id="${id}"></emoji>`

/** Where the characters begin that stand for custom emoji while a text is understood as
 * Markdown. They are nobody's: neither a mark of Markdown nor a space, so that nothing in a
 * tag is taken for either. */
const first = 0xf0000
const most = 0xfffd
const stands = /[\u{f0000}-\u{ffffd}]/gu

/** Puts one character in the place of each custom emoji. `back` writes them again as they
 * were, and `split` gives a text in pieces, with each of them where it stood. */
export function hidden(text: string, pictures: Stuck[]) {
  const tags = [...text.matchAll(tag)].slice(0, most)
  let at = 0
  return {
    // Those that somebody wrote would be taken for one of these.
    text: tags.length
      ? text.replace(new RegExp(`${tag.source}|${stands.source}`, "gu"), (one) =>
          !one.startsWith("<") ? "" : at < tags.length ? String.fromCodePoint(first + at++) : one,
        )
      : text,
    back: (made: string) =>
      tags.length
        ? made.replace(stands, (one) => tags[one.codePointAt(0)! - first]?.[0] ?? "")
        : made,
    split: (made: string): (string | Tagged)[] =>
      tags.length
        ? made.split(/([\u{f0000}-\u{ffffd}])/u).flatMap((one, i) => {
            const found = i % 2 ? tags[one.codePointAt(0)! - first] : undefined
            return found ? tagged(found, pictures) : one || []
          })
        : [made],
  }
}

/** An animated sticker is somebody else's document. Drawing one takes shapes alone, and so
 * does a platform: what it could load by an address, or set as an id or a class of this
 * page, is left out. */
export const shapesOnly = (json: string) =>
  JSON.parse(json, (key, value: unknown) => {
    if (key === "fonts" || key === "chars") return undefined
    if ((key === "ln" || key === "cl") && typeof value === "string") return undefined
    if (key === "assets" && Array.isArray(value))
      return value.filter((one: { layers?: unknown } | null) => Array.isArray(one?.layers))
    return value
  }) as object
