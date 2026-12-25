import { createFileRoute } from "@tanstack/react-router"

import { AgentPage } from "@/agent-page"
import { Contacts } from "@/contacts"
import { m } from "@/paraglide/messages"

export const Route = createFileRoute("/agents/$agentId/contacts/")({ component: One })

/** The people who write to an agent on messaging platforms. */
function One() {
  const { agentId } = Route.useParams()
  return (
    <AgentPage id={agentId} about={m.contacts_title()} back="/agents/$agentId/profile">
      {(agent) => <Contacts key={agentId} agent={agent} />}
    </AgentPage>
  )
}
