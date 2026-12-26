import { type Origin, Reply_By as By, type Reply as Told } from "@rpc/letterati/v1/conversations_pb"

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
  /** What the files are called that it came with. */
  files: string[]
  /** Where it was first, if it was only passed on. */
  from?: Pick<Origin, "by" | "name" | "signature">
}

const short = 200

export const toldReply = ({ eventId, by, agentId, text, files, forwardedFrom }: Told): Reply => ({
  event: eventId ? String(eventId) : "",
  by,
  who: agentId,
  text,
  files,
  from: forwardedFrom && originOf(forwardedFrom),
})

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
 * said. */
export function begins(text: string) {
  const all = [...text.trim().replaceAll(/\s+/g, " ")]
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
  const { event, by, who, text, files, from } = (found ?? {}) as Partial<Reply>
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
        files: Array.isArray(files) ? files.filter((f) => typeof f === "string") : [],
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
