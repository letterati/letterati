import { createClient } from "@connectrpc/connect"
import { useQuery } from "@tanstack/react-query"

import { StatusService } from "@rpc/letterati/v1/status_pb"

import { transport } from "./core"
import { refreshing } from "./refresh"

const api = createClient(StatusService, transport)
const queryKey = ["status"]
refreshing(queryKey)

/** What is in order and what is not, as far as the core knows. */
export const useStatus = () =>
  useQuery({ queryKey, queryFn: ({ signal }) => api.getStatus({}, { signal }) })
