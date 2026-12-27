import { createFileRoute } from "@tanstack/react-router"

import { AgentContexts } from "@/agent-contexts"
import { AgentPage } from "@/agent-page"
import { m } from "@/paraglide/messages"

export const Route = createFileRoute("/admin/agents/$agentId/contexts/")({
  component: All,
  // Only those of one conversation.
  validateSearch: ({ conversation }: Record<string, unknown>): { conversation?: string } =>
    typeof conversation === "string" && conversation ? { conversation } : {},
})

function All() {
  const { agentId } = Route.useParams()
  const { conversation } = Route.useSearch()
  return (
    <AgentPage id={agentId} about={m.contexts_title()}>
      {(agent) => <AgentContexts agent={agent} conversation={conversation} />}
    </AgentPage>
  )
}
