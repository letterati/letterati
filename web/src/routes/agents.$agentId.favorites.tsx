import { createFileRoute } from "@tanstack/react-router"

import { AgentPage } from "@/agent-page"
import { Favorites } from "@/favorites"
import { useAddressed } from "@/lib/addressed"
import { m } from "@/paraglide/messages"

export const Route = createFileRoute("/agents/$agentId/favorites")({ component: One })

/** The exchanges with an agent that the user keeps. */
function One() {
  const id = useAddressed(Route.useParams().agentId)
  return (
    <AgentPage id={id} about={m.favorites_title()} back="/agents/$agentId/profile">
      {(agent) => <Favorites key={id} agent={agent} />}
    </AgentPage>
  )
}
