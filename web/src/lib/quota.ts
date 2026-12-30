import { timestampMs } from "@bufbuild/protobuf/wkt"
import { useMutation, useQuery } from "@tanstack/react-query"

import type { CodingAgent, CodingQuota, CodingVendor } from "@rpc/letterati/v1/coding_agents_pb"

import { api, asConfigured, useStanding } from "./coding"
import { queries } from "./models"

const account = (roomId: string) => ["coding", "account", roomId]

/** What the coding agent in a room is paid by, and how much of its quota is used. The core
 * knows when the vendor may be asked again, so that it is asked whenever this comes into
 * sight, and now and then while it is there. */
export const useAccount = (roomId: string, enabled: boolean) =>
  useQuery({
    queryKey: account(roomId),
    queryFn: ({ signal }) => api.getCodingAccount({ roomId }, { signal }),
    refetchInterval: 5 * 60_000,
    enabled,
  })

export const useAccountAgain = (roomId: string) =>
  useMutation({
    mutationFn: () => api.getCodingAccount({ roomId, again: true }),
    onSuccess: (found) => queries.setQueryData(account(roomId), found),
  })

/** The same of a program in a Space, apart from any room. */
const accountAt = (spaceId: string, vendor: CodingVendor) => ["coding", "account", spaceId, vendor]

export const useAccountAt = (spaceId: string, vendor: CodingVendor, enabled: boolean) =>
  useQuery({
    queryKey: accountAt(spaceId, vendor),
    queryFn: ({ signal }) => api.getCodingAccount({ spaceId, vendor }, { signal }),
    refetchInterval: 5 * 60_000,
    enabled,
  })

export const useAccountAtAgain = (spaceId: string, vendor: CodingVendor) =>
  useMutation({
    mutationFn: () => api.getCodingAccount({ spaceId, vendor, again: true }),
    onSuccess: (found) => queries.setQueryData(accountAt(spaceId, vendor), found),
  })

type Window = Pick<CodingQuota, "group" | "used" | "resetsAt">

export interface Group<T extends Pick<Window, "group">> {
  name: string
  quotas: T[]
}

/** Those of one group stand together already. */
export function groupsOf<T extends Pick<Window, "group">>(quotas: T[]) {
  const all: Group<T>[] = []
  for (const q of quotas) {
    const last = all.at(-1)
    if (last?.name === q.group) last.quotas.push(q)
    else all.push({ name: q.group, quotas: [q] })
  }
  return all
}

/** What is left, in percent. */
export const leftOf = ({ used }: Pick<Window, "used">) => Math.round(100 - used)

/** What there is to say of a quota in one line: how much is left for each time, or of each
 * group where there are several, that of which the least is left. */
export function inShort<T extends Pick<Window, "group" | "used">>(quotas: T[]) {
  const groups = groupsOf(quotas)
  if (groups.length < 2) return quotas
  return groups.map(({ quotas: all }) => all.reduce((a, b) => (b.used > a.used ? b : a)))
}

const wordsOf = (name: string) =>
  name
    .toLowerCase()
    .split(/[^a-z0-9]+/)
    .filter((word) => word.length > 2)

/** Whether a model counts for a group. The vendors do not say which do, but both have the
 * name of the model's family in them. */
export const counts = (group: string, model: string) => {
  const named = wordsOf(group)
  return wordsOf(model).some((word) => named.includes(word))
}

/** When there is some of the quota again for a model, or undefined when that is not known:
 * all that is used up and counts for it has to begin anew. */
export function againAt(quotas: Window[], model: string, now = Date.now()) {
  const gone = quotas.filter((q) => q.used >= 99.5 && (!q.group || counts(q.group, model)))
  const ends = gone.map((q) => (q.resetsAt ? timestampMs(q.resetsAt) : 0))
  return ends.length > 0 && ends.every((at) => at > now) ? Math.max(...ends) : undefined
}

/** The model that the one in a room works with, which may be what its own configuration
 * says. */
export function useModel(
  room: string,
  coding: Pick<CodingAgent, "vendor" | "spaceId"> & Partial<Pick<CodingAgent, "settings">>,
  enabled: boolean,
) {
  const { model } = coding.settings ?? asConfigured
  const { standing } = useStanding(room, coding, enabled && !model)
  return model || (standing?.model ?? "")
}

/** When the coding agent in a room has some of its quota again. */
export function useAgain(
  room: string,
  coding: Parameters<typeof useModel>[1],
  enabled: boolean,
): number | undefined {
  const quotas = useAccount(room, enabled).data?.account?.quotas ?? []
  const model = useModel(room, coding, enabled)
  return enabled ? againAt(quotas, model) : undefined
}
