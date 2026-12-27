import { createFileRoute } from "@tanstack/react-router"

import { AgentContext } from "@/agent-context"
import { AgentPage } from "@/agent-page"
import { useContext } from "@/lib/agent-contexts"
import { m } from "@/paraglide/messages"

export const Route = createFileRoute("/admin/agents/$agentId/contexts/$contextId")({
  component: One,
  // The step whose request is shown, and what the list was narrowed to.
  validateSearch: ({
    step,
    conversation,
  }: Record<string, unknown>): { step?: number; conversation?: string } => ({
    ...(Number.isSafeInteger(step) && Number(step) > 0 && { step: Number(step) }),
    ...(typeof conversation === "string" && conversation && { conversation }),
  }),
})

function One() {
  const { agentId, contextId } = Route.useParams()
  const { step, conversation } = Route.useSearch()
  const number = useContext(agentId, contextId).data?.context?.number
  return (
    <AgentPage
      id={agentId}
      about={number ? `${m.context_title()} #${number}` : m.context_title()}
      back="/admin/agents/$agentId/contexts"
      search={{ conversation }}
    >
      {(agent) => (
        <AgentContext
          key={contextId}
          agent={agent}
          id={contextId}
          step={step}
          conversation={conversation}
        />
      )}
    </AgentPage>
  )
}
