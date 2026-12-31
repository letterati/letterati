import { createFileRoute } from "@tanstack/react-router"

import { ModelCalls } from "@/model-calls"
import { AgentPage } from "@/agent-page"
import { isPurpose, type Purpose } from "@/lib/model-calls"
import { m } from "@/paraglide/messages"

export const Route = createFileRoute("/admin/agents/$agentId/calls")({
  component: All,
  // Only those for one purpose.
  validateSearch: ({ purpose }: Record<string, unknown>): { purpose?: Purpose } =>
    isPurpose(purpose) ? { purpose } : {},
})

function All() {
  const { agentId } = Route.useParams()
  const { purpose } = Route.useSearch()
  const navigate = Route.useNavigate()
  return (
    <AgentPage id={agentId} about={m.calls_title()} columns>
      {(agent) => (
        <ModelCalls
          agentId={agent.id}
          purpose={purpose}
          choose={(to) => void navigate({ search: { purpose: to }, replace: true })}
        />
      )}
    </AgentPage>
  )
}
