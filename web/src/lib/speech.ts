import { fromJson, type JsonValue } from "@bufbuild/protobuf"
import { Code, ConnectError } from "@connectrpc/connect"
import { errorFromJson } from "@connectrpc/connect/protocol-connect"

import { m } from "@/paraglide/messages"
import { HeardSchema } from "@rpc/letterati/v1/conversations_pb"
import { ModelProblem_Kind, ModelProblemSchema } from "@rpc/letterati/v1/models_pb"

import { type Reason, reason } from "./models"

/** Has the core turn a recording into words, which are nothing where nobody speaks
 * in it. The core passes it on and keeps nothing. `around` are the conversation it
 * is for, or the agents, by their ids: their names are spelled right then. */
export async function hear(
  recording: Blob,
  around: string[],
  signal?: AbortSignal,
): Promise<string> {
  const to = new URLSearchParams(around.map((id) => ["around", id]))
  const answer = await fetch(`/files/hear?${to}`, {
    method: "POST",
    headers: { "Content-Type": "application/octet-stream" },
    body: recording,
    signal,
  })
  const told = (await answer.json()) as JsonValue
  if (!answer.ok)
    throw errorFromJson(told, undefined, new ConnectError(answer.statusText, Code.Unknown))
  return fromJson(HeardSchema, told, { ignoreUnknownFields: true }).text.trim()
}

/** Why there are no words, and whether the same recording may still become some. */
export interface Unheard extends Reason {
  again: boolean
}

export const silent = (): Unheard => ({ text: m.speak_silent(), again: false })

export function unheard(error: unknown): Unheard {
  // What the browser itself says of a line that broke is no such error.
  const told = error instanceof ConnectError ? error : undefined
  const problem = told?.findDetails(ModelProblemSchema)[0]
  if (problem?.kind === ModelProblem_Kind.NOT_CONNECTED && !problem.provider)
    return { text: m.speak_nobody(), again: true }
  if (problem) return { ...reason(told)!, again: true }
  if (told?.code === Code.ResourceExhausted) return { text: m.speak_long(), again: false }
  // Too little of it for the core to know what it is.
  if (told?.code === Code.InvalidArgument) return silent()
  return { text: m.speak_lost(), again: true }
}

/** Why the browser does not record. */
export function refused(error: unknown): Unheard {
  const { name } = error as { name?: string }
  const text =
    name === "NotAllowedError"
      ? m.speak_denied
      : name === "NotFoundError"
        ? m.speak_no_microphone
        : m.speak_no_start
  return { text: text(), again: false }
}

const wide = /[\p{Script=Han}\p{Script=Hiragana}\p{Script=Katakana}\u3000-\u303f\uff00-\uffef]/u

/** The space that belongs between two pieces of writing, if one does. */
function gap(before: string, after: string) {
  const [last = ""] = /.$/su.exec(before) ?? []
  const [first = ""] = /^./su.exec(after) ?? []
  if (!last || /[\s([{“‘/@]/.test(last) || !/[\p{L}\p{N}(“‘"]/u.test(first)) return ""
  return wide.test(last) || wide.test(first) ? "" : " "
}

/** Puts words into others at a place, and says where they end. */
export function insert(text: string, place: number, words: string) {
  const before = text.slice(0, place)
  const after = text.slice(place)
  const until = before + gap(before, words) + words
  return { text: until + gap(words, after) + after, place: until.length }
}

/** A length of time as players show it. */
export function clock(seconds: number) {
  const all = Math.floor(seconds)
  return `${Math.floor(all / 60)}:${String(all % 60).padStart(2, "0")}`
}
