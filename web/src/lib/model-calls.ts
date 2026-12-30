import { createClient } from "@connectrpc/connect"
import { keepPreviousData, useInfiniteQuery } from "@tanstack/react-query"

import { m } from "@/paraglide/messages"
import { type Call, Call_State as State, CallService } from "@rpc/letterati/v1/calls_pb"

import { transport } from "./core"
import { briefly } from "./models"
import { brieflyOf } from "./voices"

const api = createClient(CallService, transport)

const purposes = {
  search: m.use_search,
  draw: m.use_draw,
  speak: m.use_speech,
  hear: m.use_hearing,
  title: m.calls_room_titles,
}
export type Purpose = keyof typeof purposes

/** An address may say anything, and a core that is newer than the page may know more. */
export const isPurpose = (of: unknown): of is Purpose =>
  typeof of === "string" && Object.hasOwn(purposes, of)

export const purposeName = (of: string) => (isPurpose(of) ? purposes[of]() : of)

/** The calls of models that were made beside an agent's own steps, or for everybody and nobody
 * where none is named, the latest first. What they come to stands on the first page only. */
export const useCalls = (agentId = "", purpose = "") =>
  useInfiniteQuery({
    queryKey: ["calls", agentId, purpose],
    queryFn: ({ pageParam: before, signal }) =>
      api.listCalls({ agentId, purpose, before }, { signal }),
    initialPageParam: 0n,
    getNextPageParam: (last) => (last.older ? last.calls.at(-1)?.id : undefined),
    placeholderData: keepPreviousData,
  })

/** Dollars, with the digits that a small sum needs; a dash for one that nobody knows. */
export const cost = (dollars?: number) =>
  dollars === undefined ? "—" : `$${dollars.toFixed(dollars > 0 && dollars < 0.01 ? 4 : 2)}`

/** Whether a call brought nothing. */
export const cameToNothing = ({ state }: Call) => state !== State.DONE && state !== State.GOING_ON

/** How a call ended, in few words. */
export const outcome = ({ state, why, purpose }: Call) =>
  ({
    [State.UNSPECIFIED]: "",
    [State.GOING_ON]: m.calls_going_on(),
    [State.DONE]: m.calls_done(),
    [State.INTERRUPTED]: m.calls_interrupted(),
    [State.STOPPED]: m.calls_stopped(),
    [State.LATE]: m.calls_late(),
    [State.EMPTY]: m.calls_empty(),
    [State.FAILED]: (purpose === "speak" ? brieflyOf : briefly)(why),
  })[state] ?? ""
