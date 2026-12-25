import { createClient } from "@connectrpc/connect"
import { useQuery } from "@tanstack/react-query"

import { ReminderService } from "@rpc/letterati/v1/reminders_pb"

import { transport } from "./core"

const api = createClient(ReminderService, transport)

/** What an agent wants to be woken for, and what of that is over. */
export const useReminders = (agentId: string) =>
  useQuery({
    queryKey: ["reminders", agentId],
    queryFn: ({ signal }) => api.listReminders({ agentId }, { signal }),
    // They come while the page is open.
    refetchInterval: 30_000,
  })
