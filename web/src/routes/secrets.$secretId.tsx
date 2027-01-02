import { Code, ConnectError } from "@connectrpc/connect"
import { Seal } from "@letterati/react"
import { useQuery } from "@tanstack/react-query"
import { createFileRoute, Link } from "@tanstack/react-router"
import { cn } from "cn"

import { addressOf } from "@/lib/address"
import { useAgents } from "@/lib/agents"
import { personOf } from "@/lib/coding"
import { portraitOf } from "@/lib/portrait"
import { useRoom } from "@/lib/rooms"
import { api, useSecret } from "@/lib/secrets"
import { Missing } from "@/missing"
import { Page } from "@/page"
import { m } from "@/paraglide/messages"
import { ReadFailed } from "@/read-failed"
import { Secret } from "@/secret"
import { buttonVariants } from "@/ui/button"
import type { SecretRequest } from "@rpc/letterati/v1/secrets_pb"

export const Route = createFileRoute("/secrets/$secretId")({ component: One })

/** What an agent asks the user for, by itself: a messaging platform leads here. */
function One() {
  const { secretId: id } = Route.useParams()
  const { data, error, refetch } = useQuery({
    queryKey: ["secrets", id],
    queryFn: async ({ signal }) => (await api.getSecretRequest({ id }, { signal })).request,
  })
  const request = useSecret(data)
  if (error) {
    const { code } = ConnectError.from(error)
    return code === Code.NotFound || code === Code.InvalidArgument ? (
      <Missing />
    ) : (
      <ReadFailed again={refetch} className="p-6" />
    )
  }
  return request ? <Asked key={id} request={request} /> : null
}

function Asked({ request }: { request: SecretRequest }) {
  const { agentId, conversationId } = request
  const agents = useAgents()
  const found = useRoom(conversationId)
  const agent = agents?.find((a) => a.id === agentId)
  const coding = [found?.room.codingAgent, ...(found?.room.formerCodingAgents ?? [])].find(
    (one) => one?.id === agentId,
  )
  const who = agent ?? (coding && personOf(coding))
  if (!who) return null
  const home = agents?.find((a) => a.mainConversationId === conversationId)
  const way = cn(buttonVariants({ variant: "outline" }), "max-md:h-11")
  return (
    <Page title={m.secret_page()} back="/" below>
      <div className="mx-auto grid w-130 max-w-full grid-cols-[minmax(0,1fr)] gap-4 md:pt-10">
        <div className="flex min-w-0 items-center gap-2.5">
          <Seal {...portraitOf(who)} size={30} />
          <p className="ui min-w-0 truncate">{m.secret_page_asks({ name: who.name })}</p>
        </div>
        <Secret of={request} name={who.name} />
        <div>
          {home ? (
            <Link to="/agents/$agentId" params={{ agentId: addressOf(home) }} className={way}>
              {m.secret_talk()}
            </Link>
          ) : (
            <Link to="/rooms/$roomId" params={{ roomId: conversationId }} className={way}>
              {m.secret_talk()}
            </Link>
          )}
        </div>
      </div>
    </Page>
  )
}
