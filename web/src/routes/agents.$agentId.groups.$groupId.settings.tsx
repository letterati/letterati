import { createFileRoute } from "@tanstack/react-router"

import { GroupSettings } from "@/group-settings"
import { useAddressed } from "@/lib/addressed"
import { useAgents } from "@/lib/agents"
import { Missing } from "@/missing"

export const Route = createFileRoute("/agents/$agentId/groups/$groupId/settings")({
  component: One,
})

function One() {
  const { agentId, groupId } = Route.useParams()
  const id = useAddressed(agentId)
  const agents = useAgents()
  if (!agents) return null
  const agent = agents.find((a) => a.id === id)
  return agent ? <GroupSettings key={`${id} ${groupId}`} agent={agent} id={groupId} /> : <Missing />
}
