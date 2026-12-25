import { createClient } from "@connectrpc/connect"
import { useQuery } from "@tanstack/react-query"

import { m } from "@/paraglide/messages"
import { type Forward, ForwardService, ForwardState } from "@rpc/letterati/v1/forwards_pb"

import { transport } from "./core"

export const api = createClient(ForwardService, transport)

/** The port forwards of an agent. They are asked for anew together with the Spaces
 * they are in (lib/spaces): the core says that something has changed there. */
export const useForwards = (agentId: string) =>
  useQuery({
    queryKey: ["spaces", "forwards", agentId],
    queryFn: ({ signal }) => api.listForwards({ agentId }, { signal }),
  })

/** Where one leads. */
export const target = ({ to }: Forward) =>
  to.case === "path" ? to.value : m.forward_port({ port: to.value ?? 0 })

/** What is wrong with where it leads; nothing when it opens, and when nobody can tell:
 * then the Space says by itself what is the matter. */
export const trouble = ({ state }: Forward) =>
  ({
    [ForwardState.UNSPECIFIED]: undefined,
    [ForwardState.THERE]: undefined,
    [ForwardState.SILENT]: m.forward_silent(),
    [ForwardState.MISSING]: m.forward_missing(),
    [ForwardState.UNREADABLE]: m.forward_unreadable(),
  })[state]
