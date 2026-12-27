import {
  type Event,
  type Origin,
  Reply_By as By,
  type Reply as Told,
} from "@rpc/letterati/v1/conversations_pb"

import { isKept, type Kept, keptOf } from "./files"
import { characters, untagged } from "./stickers"
import { store } from "./store"
import { setWords, useWords } from "./words"

export { By }

/** The message that another is a reply to, as much of it as is known. */
export interface Reply {
  /** Its event; empty when it is not in the conversation. */
  event: string
  by: By
  /** Whoever said it, unless that was the user or Letterati. */
  who: string
  /** How it begins, or the part of it that was picked out. */
  text: string
  /** The pictures of the custom emoji in that, as far as the page has them. */
  emoji?: Kept[]
  /** What the files are called that it came with. */
  files: string[]
  /** The sticker that it was: the emoji it stands for, and its picture if the page has it. */
  sticker?: { emoji: string; file?: Kept }
  /** Where it was first, if it was only passed on. */
  from?: Pick<Origin, "by" | "name" | "signature">
}

const short = 200

export const toldReply = ({
  eventId,
  by,
  agentId,
  text,
  files,
  sticker,
  forwardedFrom,
}: Told): Reply => ({
  event: eventId ? String(eventId) : "",
  by,
  who: agentId,
  text,
  files,
  sticker: sticker && { emoji: sticker.emoji },
  from: forwardedFrom && originOf(forwardedFrom),
})

/** One with the pictures of the message itself, where the page has that: what is told of it
 * is words alone. A part that was picked out of it stays as it is told. */
export function pictured(reply: Reply, original?: Event): Reply {
  if (original?.body.case !== "message") return reply
  const { text, emoji, files } = original.body.value
  const sticker = files.find((f) => f.sticker)
  return {
    ...reply,
    ...(emoji.length > 0 &&
      begins(untagged(text, emoji)) === reply.text && {
        text: begins(text),
        emoji: emoji.map(keptOf),
      }),
    ...(sticker && { sticker: stickerOf(keptOf(sticker)) }),
  }
}

export const stickerOf = (file: Kept) => ({ emoji: file.sticker?.emoji ?? "", file })

const originOf = ({ by, name, signature }: Pick<Origin, "by" | "name" | "signature">) => ({
  by,
  name,
  signature,
})

/** The message that is to be shown in a conversation, by its event, and whether it is in
 * sight already. */
export const sought = store<{ conversation: string; event: string; found?: boolean } | undefined>(
  undefined,
)

/** What a message begins with, on one line, as Letterati has it too once the reply is
 * said. No custom emoji is cut in two. */
export function begins(text: string) {
  const all = characters(text.trim().replaceAll(/\s+/g, " "))
  return all.length > short ? `${all.slice(0, short).join("")}…` : all.join("")
}

export function readReply(kept: string): Reply | undefined {
  try {
    return replyOf(JSON.parse(kept))
  } catch {
    return undefined
  }
}

/** It, if that is one that can be sent. */
export function replyOf(found: unknown): Reply | undefined {
  const { event, by, who, text, emoji, files, sticker, from } = (found ?? {}) as Partial<Reply>
  return typeof event === "string" &&
    /^\d+$/.test(event) &&
    typeof by === "number" &&
    typeof who === "string" &&
    typeof text === "string"
    ? {
        event,
        by,
        who,
        text,
        emoji: Array.isArray(emoji) ? emoji.filter(isKept) : undefined,
        files: Array.isArray(files) ? files.filter((f) => typeof f === "string") : [],
        sticker:
          typeof sticker?.emoji === "string"
            ? { emoji: sticker.emoji, file: isKept(sticker.file) ? sticker.file : undefined }
            : undefined,
        from: typeof from?.name === "string" ? originOf(from) : undefined,
      }
    : undefined
}

const keptAs = (draft: string) => `${draft}/reply`

/** What the words are a reply to that are not sent yet. It is kept with them. */
export function useReply(draft: string) {
  const kept = useWords(keptAs(draft))
  return kept ? readReply(kept) : undefined
}

export const setReply = (draft: string, reply?: Reply) =>
  setWords(keptAs(draft), reply ? JSON.stringify(reply) : "")

/** Puts back one whose words came back, unless another was chosen meanwhile. */
export const putBackReply = (draft: string, reply: Reply) =>
  setWords(keptAs(draft), (now) => now || JSON.stringify(reply))
