import { Seal } from "@letterati/react"
import { createFileRoute, Navigate } from "@tanstack/react-router"

import { AgentSelf } from "@/agent-self"
import { useAgents } from "@/lib/agents"
import { Missing } from "@/missing"
import { Page } from "@/page"

export const Route = createFileRoute("/admin/agents/$agentId")({ component: One })

/** Who an agent is. Until it wakes, that stands on its letter. */
function One() {
  const { agentId } = Route.useParams()
  const agents = useAgents()
  const agent = agents?.find((a) => a.id === agentId)
  if (!agents) return null
  if (!agent) return <Missing />
  if (!agent.awake) return <Navigate to="/agents/$agentId" params={{ agentId }} replace />
  return (
    <Page
      key={agentId}
      title={
        <>
          <Seal name={agent.name} hue={agent.hue} size={24} />
          <span className="truncate">{agent.name}</span>
        </>
      }
      back="/admin/agents"
      below
    >
      <div className="grid grid-cols-[minmax(0,1fr)] gap-8">
        <AgentSelf agent={agent} />
      </div>
    </Page>
  )
}
