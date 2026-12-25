import { ConnectError, createClient } from "@connectrpc/connect"
import { useMutation, useQuery } from "@tanstack/react-query"

import { m } from "@/paraglide/messages"
import { IMError_Kind as Refusal, IMErrorSchema, IMService } from "@rpc/letterati/v1/im_pb"

import { listen, transport } from "./core"
import { queries } from "./models"

export const api = createClient(IMService, transport)

const queryKey = ["im"]
const refresh = () => queries.invalidateQueries({ queryKey })

/** What a platform is called here, by the name the core has for it. */
export const platformName = (name: string) => (name === "Feishu" ? m.im_feishu() : name)

/** The messaging platforms there are, and what an agent has on each. */
export const usePlatforms = (agentId: string) =>
  useQuery({
    queryKey: [...queryKey, "platforms", agentId],
    queryFn: ({ signal }) => api.listIMPlatforms({ agentId }, { signal }),
    select: (all) => ({
      ...all,
      platforms: all.platforms.map((one) => ({ ...one, name: platformName(one.name) })),
    }),
  })

/** What agents said in a conversation that is not on the platform it was for,
 * by its event: its words, and each of its files. */
export const useUndelivered = (conversationId: string, enabled: boolean) =>
  useQuery({
    queryKey: [...queryKey, "undelivered", conversationId],
    queryFn: ({ signal }) => api.listUndelivered({ conversationId }, { signal }),
    select: ({ messages }) => Map.groupBy(messages, (one) => one.eventId),
    enabled,
  }).data

/** The core says a number, and another one after every change. */
let told: bigint | undefined
listen(({ im }) => {
  if (im === told) return
  told = im
  void refresh()
})

/** Does something about an account, and then shows what is true. */
export const useAct = <T, R = unknown>(act: (value: T) => Promise<R>) =>
  useMutation({ mutationFn: act, onSettled: refresh })

/** Why the core did not do what it was asked to. */
export function refusal(error: unknown, platform: string): string {
  const why = ConnectError.from(error).findDetails(IMErrorSchema)[0]
  switch (why?.kind) {
    case Refusal.CREDENTIAL:
      return m.im_wrong_token({ platform })
    case Refusal.TAKEN:
      return m.im_taken({ agent: why.agent })
    case Refusal.UNREACHABLE:
      return m.im_unreachable({ platform })
    default:
      return m.models_failed()
  }
}

/** What a person or an account is called there. */
export const called = ({ name, handle }: { name: string; handle: string }) =>
  name && handle ? `${name} (@${handle})` : name || (handle && `@${handle}`)
