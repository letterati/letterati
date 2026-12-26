import { createFileRoute } from "@tanstack/react-router"

import { AgentPage } from "@/agent-page"
import { Contacts } from "@/contacts"
import { useAddressed } from "@/lib/addressed"
import { m } from "@/paraglide/messages"

export const Route = createFileRoute("/agents/$agentId/contacts/")({ component: One })

/** The people who write to an agent on messaging platforms. */
function One() {
  const id = useAddressed(Route.useParams().agentId)
  return (
    <AgentPage id={id} about={m.contacts_title()} back="/agents/$agentId/profile">
      {(agent) => <Contacts key={id} agent={agent} />}
    </AgentPage>
  )
}
