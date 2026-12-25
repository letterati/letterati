import { createFileRoute } from "@tanstack/react-router"

import { AgentPage } from "@/agent-page"
import { usePlatforms } from "@/lib/im"
import { PlatformPart, WherePart } from "@/messaging"
import { m } from "@/paraglide/messages"
import type { Agent } from "@rpc/letterati/v1/agents_pb"

export const Route = createFileRoute("/admin/agents/$agentId/im")({ component: One })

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
  const { data, error } = usePlatforms(agent.id)
  if (!data) return error && <p className="ui text-stuck">{m.reminders_failed()}</p>
  return (
    <>
      <p className="ui max-w-prose text-pretty">{m.im_about({ name: agent.name })}</p>
      {data.platforms.map((one) => (
        <PlatformPart key={one.id} agent={agent} platform={one} />
      ))}
      <WherePart agent={agent} all={data} />
    </>
  )
}
