import { createFileRoute } from "@tanstack/react-router"

import { ContactPage } from "@/contacts"
import { useAgents } from "@/lib/agents"
import { Missing } from "@/missing"

export const Route = createFileRoute("/agents/$agentId/contacts/$contactId")({ component: One })

function One() {
  const { agentId, contactId } = Route.useParams()
  const agents = useAgents()
  if (!agents) return null
  const agent = agents.find((a) => a.id === agentId)
  return agent ? <ContactPage key={contactId} agent={agent} id={contactId} /> : <Missing />
}
