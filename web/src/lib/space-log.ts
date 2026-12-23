import { keepPreviousData, useInfiniteQuery, useQuery } from "@tanstack/react-query"

import { m } from "@/paraglide/messages"
import {
  type SpaceAction,
  SpaceAction_Kind as Kind,
  SpaceAction_State as State,
} from "@rpc/letterati/v1/spaces_pb"

import { api, logKey as key } from "./spaces"

/** What agents did in a Space, or one of them, the newest first. */
export const useLog = (spaceId: string, agentId = "") =>
  useInfiniteQuery({
    queryKey: [...key, spaceId, agentId],
    queryFn: ({ pageParam: before, signal }) =>
      api.listSpaceActions({ spaceId, agentId, before }, { signal }),
    initialPageParam: 0n,
    getNextPageParam: ({ more, actions }) => (more ? actions.at(-1)?.id : undefined),
    placeholderData: keepPreviousData,
  })

export const useEntry = (id: bigint) =>
  useQuery({
    queryKey: [...key, "one", String(id)],
    queryFn: ({ signal }) => api.getSpaceAction({ id }, { signal }),
  })

/** How something ended, in a word: nothing when it simply went well. What has
 * no end yet may have one the core cannot know of, while the Space is not
 * connected. */
export function outcome(
  { kind, state, exitCode }: Pick<SpaceAction, "kind" | "state" | "exitCode">,
  connected: boolean,
): string | undefined {
  switch (state) {
    case State.DONE:
      return undefined
    case State.EXITED:
      return exitCode === 0 ? undefined : m.space_log_code({ code: exitCode })
    case State.RUNNING:
      return connected ? m.space_log_running() : m.space_log_was_running()
    case State.STOPPED:
      return m.space_log_stopped()
    case State.TIMED_OUT:
      return m.space_log_timed_out()
    case State.FAILED:
      return kind === Kind.COMMAND ? m.space_log_not_started() : m.space_log_not_written()
    default:
      return m.space_log_unknown()
  }
}
