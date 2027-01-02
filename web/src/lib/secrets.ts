import { createClient } from "@connectrpc/connect"

import type { Event } from "@rpc/letterati/v1/conversations_pb"
import {
  type SecretRequest,
  SecretRequest_State as State,
  SecretService,
} from "@rpc/letterati/v1/secrets_pb"

import { listen, transport } from "./core"
import { store } from "./store"

export const api = createClient(SecretService, transport)

/** How much the core takes for each. */
export const biggest = 64 * 1024

/** What the user has yet to enter, the first asked first, as the stream told it last. */
const waiting = store<readonly SecretRequest[]>([])
/** What was over while this page was open, by its id. */
const over = store<ReadonlyMap<string, SecretRequest>>(new Map())

export const isOver = ({ state }: SecretRequest) =>
  state === State.DONE || state === State.DECLINED || state === State.WITHDRAWN

const ended = (requests: SecretRequest[]) => {
  if (requests.length > 0)
    over.set(new Map([...over.get(), ...requests.map((r) => [r.id, r] as const)]))
}

listen(({ secrets, events }) => {
  ended(events.flatMap(({ body }) => (body.case === "secretSettled" ? body.value : [])))
  if (secrets.length > 0 || waiting.get().length > 0) waiting.set(secrets)
})

/** How far one that is not over has come: each time it is entered it is sent, may run, and is
 * open again if nothing came of it. */
const far = ({ tries, state }: SecretRequest) =>
  3 * tries + [State.SENDING, State.RUNNING, State.OPEN].indexOf(state)

/** The later one of two tellings of a request that is not over. The stream mostly tells of it a
 * moment after the core answered, but a command that is done at once is told of there before the
 * answer comes that it runs. */
export const later = (known: SecretRequest, answer: SecretRequest) =>
  far(answer) > far(known) ? answer : known

/** Takes in what the core answered about one. */
export function told(request: SecretRequest) {
  if (isOver(request)) ended([request])
  else waiting.set(waiting.get().map((r) => (r.id === request.id ? later(r, request) : r)))
}

const now = (request: SecretRequest, all: readonly SecretRequest[], gone: typeof over) =>
  gone.get().get(request.id) ?? all.find((r) => r.id === request.id) ?? request

/** One as it stands now. What it was told with may be older. */
export function useSecret<T extends SecretRequest | undefined>(request: T) {
  const all = waiting.use()
  over.use()
  return request && now(request, all, over)
}

/** What happened in a conversation, with what was asked for there as that stands now. */
export function useAsked(events: Event[]) {
  const all = waiting.use()
  over.use()
  return events.map((e) => {
    if (e.body.case !== "secret") return e
    const value = now(e.body.value, all, over)
    return value === e.body.value ? e : { ...e, body: { case: "secret" as const, value } }
  })
}

/** What waits for the user to enter it, in one conversation or anywhere. */
export function useWaiting(conversation?: string) {
  const gone = over.use()
  return waiting
    .use()
    .filter((r) => !gone.has(r.id) && (!conversation || r.conversationId === conversation))
}

/** The conversations where something waits for that. */
export const useAskedIn = () => new Set(useWaiting().map((r) => r.conversationId))

/** Whether what is asked for is on the screen, by its id. One that is not drawn is not there. */
export const sight = store<ReadonlyMap<string, boolean>>(new Map())
