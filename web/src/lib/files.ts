import type { File as Told } from "@rpc/letterati/v1/conversations_pb"

import type { Stuck } from "./stickers"

/** A file of a message, or of one that is being written, as the core keeps it. */
export interface Kept {
  id: string
  name: string
  type: string
  size: number
  /** Of a picture that can be shown, as it is seen; 0 for everything else. */
  width: number
  height: number
  /** There is a smaller copy of it, to stand among what is said. */
  small: boolean
  /** Of a voice message, what became of it: "heard" when its words are the
   * message's, or why there are none. */
  voice?: string
  /** What it is as a sticker or a custom emoji. */
  sticker?: Stuck["sticker"]
}

export const keptOf = ({
  id,
  name,
  type,
  size,
  width,
  height,
  small,
  voice,
  sticker,
}: Told): Kept => ({
  id,
  name,
  type,
  size: Number(size),
  width,
  height,
  small,
  ...(voice && { voice }),
  ...(sticker && {
    sticker: {
      format: sticker.format,
      emoji: sticker.emoji,
      emojiId: sticker.emojiId,
      name: sticker.name,
    },
  }),
})

/** Whether the message is one that the user spoke. */
export const isSpoken = (files: Kept[]) => files.some((f) => f.voice)

/** What an earlier page kept, or another version of it. */
export const isKept = (found: unknown): found is Kept => {
  const f = found as Partial<Kept> | null
  return (
    typeof f?.id === "string" &&
    typeof f.name === "string" &&
    typeof f.type === "string" &&
    [f.size, f.width, f.height].every((n) => typeof n === "number") &&
    typeof f.small === "boolean" &&
    (f.sticker === undefined || typeof f.sticker?.emoji === "string")
  )
}

/** The core serves it there, for whoever is logged in. */
export const address = ({ id }: Pick<Kept, "id">, as: "" | "?small" | "?play" | "?download" = "") =>
  `/files/${id}${as}`

/** A size as one reads it, in the units people compare them by. */
export function sized(bytes: number, locale: string) {
  const units = ["kilobyte", "megabyte", "gigabyte"]
  let size = bytes / 1024
  while (size >= 1024 && units.length > 1) {
    size /= 1024
    units.shift()
  }
  // Whatever there is of it, it is not nothing.
  const shown = bytes > 0 ? Math.max(size, 0.1) : 0
  return shown.toLocaleString(locale, {
    style: "unit",
    unit: units[0],
    maximumFractionDigits: shown < 10 ? 1 : 0,
  })
}

type Clipboard = Pick<DataTransfer, "getData"> & { files: ArrayLike<File> }

/** What one means to paste, where it is files and no words. A program that
 * copies words often adds a picture of them, and a file manager adds the names
 * of the files. */
export function pasted(from: Clipboard): File[] {
  const files = Array.from(from.files)
  const lines = from.getData("text/plain").split(/\r?\n/).filter(Boolean)
  const names = lines.every((line) => files.some((f) => line.endsWith(f.name)))
  return names ? files : []
}

/** More than this is no longer read in the box that one writes in, and among what was said
 * it stands in the way. */
const longest = 2000
const mostLines = 30

/** Words that are pasted, as a file, where there are so many that they are rather that;
 * nothing for all others. `taken` are the names of the files that are there. */
export function asFile(words: string, taken: string[] = []): File | undefined {
  const text = words.replaceAll(/\r\n?/g, "\n")
  const lines = text.trimEnd().split("\n").length
  if (text.trim() === "" || (text.length <= longest && lines <= mostLines)) return undefined
  let name = "pasted-text.txt"
  for (let n = 2; taken.includes(name); n++) name = `pasted-text-${n}.txt`
  return new File([text], name, { type: "text/plain" })
}
