import { createClient } from "@connectrpc/connect"
import { keepPreviousData, useInfiniteQuery } from "@tanstack/react-query"

import { m } from "@/paraglide/messages"
import { type Job, Job_State as State, JobService } from "@rpc/letterati/v1/jobs_pb"

import { transport } from "./core"
import { briefly } from "./models"
import { brieflyOf } from "./voices"

const api = createClient(JobService, transport)

const purposes = { search: m.use_search, draw: m.use_draw, speak: m.use_speech }
export type Purpose = keyof typeof purposes

/** An address may say anything, and a core that is newer than the page may know more. */
export const isPurpose = (of: unknown): of is Purpose =>
  typeof of === "string" && Object.hasOwn(purposes, of)

export const purposeName = (of: string) => (isPurpose(of) ? purposes[of]() : of)

/** The calls of a model that were made for an agent beside its own steps, the latest first.
 * What they come to stands on the first page only. */
export const useJobs = (agentId: string, purpose = "") =>
  useInfiniteQuery({
    queryKey: ["jobs", agentId, purpose],
    queryFn: ({ pageParam: before, signal }) =>
      api.listJobs({ agentId, purpose, before }, { signal }),
    initialPageParam: 0n,
    getNextPageParam: (last) => (last.older ? last.jobs.at(-1)?.id : undefined),
    placeholderData: keepPreviousData,
  })

/** Dollars, with the digits that a small sum needs; a dash for one that nobody knows. */
export const cost = (dollars?: number) =>
  dollars === undefined ? "—" : `$${dollars.toFixed(dollars > 0 && dollars < 0.01 ? 4 : 2)}`

/** Whether a job brought nothing. */
export const cameToNothing = ({ state }: Job) => state !== State.DONE && state !== State.GOING_ON

/** How a job ended, in few words. */
export const outcome = ({ state, why, purpose }: Job) =>
  ({
    [State.UNSPECIFIED]: "",
    [State.GOING_ON]: m.jobs_going_on(),
    [State.DONE]: m.jobs_done(),
    [State.INTERRUPTED]: m.jobs_interrupted(),
    [State.STOPPED]: m.jobs_stopped(),
    [State.LATE]: m.jobs_late(),
    [State.EMPTY]: m.jobs_empty(),
    [State.FAILED]: (purpose === "speak" ? brieflyOf : briefly)(why),
  })[state] ?? ""
