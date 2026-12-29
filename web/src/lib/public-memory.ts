import { createClient } from "@connectrpc/connect"
import { useQuery } from "@tanstack/react-query"

import { MemoryService } from "@rpc/letterati/v1/memory_pb"

import { transport } from "./core"
import { refreshing } from "./refresh"

const api = createClient(MemoryService, transport)

const queryKey = ["public-memory"]
const refresh = refreshing(queryKey)

/** What an agent keeps for all of its conversations, and all there was before. */
export const usePublicMemory = (agentId: string) =>
  useQuery({
    queryKey: [...queryKey, agentId],
    queryFn: ({ signal }) => api.getPublicMemory({ agentId }, { signal }),
  })

/** Writes another version of it. The page knows what became of it by the time it is done,
 * and also when the agent was faster. */
export async function setPublicMemory(agentId: string, text: string, basedOn: number) {
  try {
    await api.setPublicMemory({ agentId, text, basedOn })
  } finally {
    await refresh()
  }
}
