import { createFileRoute } from "@tanstack/react-router"

import { AgentPage } from "@/agent-page"
import { m } from "@/paraglide/messages"
import { Timeline } from "@/timeline"

export const Route = createFileRoute("/admin/agents/$agentId/timeline")({ component: One })

function One() {
  const { agentId } = Route.useParams()
  return (
    <AgentPage id={agentId} about={m.timeline_title()}>
      {(agent) => <Timeline key={agentId} agent={agent} />}
    </AgentPage>
  )
}
