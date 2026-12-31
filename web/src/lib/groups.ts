import { Code, ConnectError, createClient } from "@connectrpc/connect"
import { useMutation, useQuery } from "@tanstack/react-query"

import { m } from "@/paraglide/messages"
import {
  type Group,
  GroupAccess,
  type GroupAgent,
  type GroupPerson,
  GroupService,
} from "@rpc/letterati/v1/groups_pb"

import { transport } from "./core"
import { refreshing } from "./refresh"
import { speakTo, useSwitched } from "./rooms"

const api = createClient(GroupService, transport)

const queryKey = ["groups"]
const refresh = refreshing(queryKey)

/** The groups on messaging platforms that an agent was ever brought into, the latest
 * first. */
export const useGroups = (agentId: string, enabled = true) =>
  useQuery({
    queryKey: [...queryKey, "of", agentId],
    queryFn: ({ signal }) => api.listGroups({ agentId }, { signal }),
    enabled,
  })

/** One of them, with everybody else who said something there. Nothing until that is known,
 * and null when there is none. */
export function useGroup(id: string): {
  group?: Group | null
  people: GroupPerson[]
  failed: boolean
  again(): unknown
} {
  const {
    data,
    error,
    refetch: again,
  } = useQuery({
    queryKey: [...queryKey, id],
    queryFn: ({ signal }) => api.getGroup({ id }, { signal }),
  })
  const recipientId = useSwitched(id)
  const code = error && ConnectError.from(error).code
  if (code === Code.NotFound || code === Code.InvalidArgument)
    return { group: null, people: [], failed: false, again }
  const group = data?.group
  return {
    group: group && recipientId ? { ...group, recipientId } : group,
    people: data?.people ?? [],
    failed: !!error && !data,
    again,
  }
}

/** Has the user's whispers in a group go to another agent from now on. */
export const whisperTo = (id: string, agentId: string) => speakTo(id, agentId, refresh)

/** Decides on an agent in a group. */
export const useGroupAccess = (id: string, agentId: string) =>
  useMutation({
    mutationFn: (access: GroupAccess) => api.setGroupAccess({ id, agentId, access }),
    onSettled: refresh,
  })

export async function setGroupWakes(agentId: string, wakes: number) {
  await api.setGroupRules({ agentId, wakes })
  await refresh()
}

/** Asks the platforms again whether they keep what is said in groups from an agent. */
export const useHearing = (agentId: string) =>
  useMutation({
    mutationFn: () => api.checkGroupHearing({ agentId }),
    onSettled: refresh,
  })

/** What an agent keeps about a group, and all there was before. */
export const useGroupMemory = (id: string, agentId: string) =>
  useQuery({
    queryKey: [...queryKey, id, "memory", agentId],
    queryFn: ({ signal }) => api.getGroupMemory({ id, agentId }, { signal }),
  })

/** Writes another version of it. The page knows what became of it by the time it is done,
 * and also when the agent was faster. */
export async function setGroupMemory(
  of: { id: string; agentId: string },
  text: string,
  basedOn: number,
) {
  try {
    await api.setGroupMemory({ ...of, text, basedOn })
  } finally {
    await refresh()
  }
}

/** How it stands with an agent in a group. */
export type Standing = "allowed" | "muted" | "undecided" | "left" | "blocked"

export function standingIn({ access, present }: Pick<GroupAgent, "access" | "present">): Standing {
  if (access === GroupAccess.BLOCKED) return "blocked"
  if (!present) return "left"
  if (access === GroupAccess.ALLOWED) return "allowed"
  return access === GroupAccess.MUTED ? "muted" : "undecided"
}

/** Those who take part, and to whom the user can whisper. */
export const partOf = ({ agents }: Pick<Group, "agents">) =>
  agents.filter((one) => standingIn(one) === "allowed")

/** What a group is called. Not every platform has it that they have a name. */
export const groupName = ({ name }: { name: string }) => name || m.group_unnamed()
