import { createFileRoute } from "@tanstack/react-router"

import { AgentPage } from "@/agent-page"
import { usePlatforms } from "@/lib/im"
import { PlatformPart } from "@/messaging"
import { m } from "@/paraglide/messages"
import { ReadFailed } from "@/read-failed"
import type { Agent } from "@rpc/letterati/v1/agents_pb"

export const Route = createFileRoute("/admin/agents/$agentId/im")({
  component: One,
  // The platform that the page is opened to pair an account on.
  validateSearch: ({ pair }: Record<string, unknown>): { pair?: string } =>
    typeof pair === "string" && pair ? { pair } : {},
})

function One() {
  const { agentId } = Route.useParams()
  return (
    <AgentPage id={agentId} about={m.im_title()}>
      {(agent) => <Platforms agent={agent} />}
    </AgentPage>
  )
}

/** Where an agent can be reached besides here. */
function Platforms({ agent }: { agent: Agent }) {
  const { data, error, refetch } = usePlatforms(agent.id)
  const { pair } = Route.useSearch()
  if (!data) return error && <ReadFailed again={refetch} />
  return (
    <>
      <p className="ui max-w-prose text-pretty">{m.im_about({ name: agent.name })}</p>
      {data.platforms.map((one) => (
        <PlatformPart key={one.id} agent={agent} platform={one} pair={one.id === pair} />
      ))}
    </>
  )
}
