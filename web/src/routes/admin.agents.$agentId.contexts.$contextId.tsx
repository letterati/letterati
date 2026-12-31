import { createFileRoute } from "@tanstack/react-router"

import { AgentContext } from "@/agent-context"
import { AgentPage } from "@/agent-page"
import { useContext } from "@/lib/agent-contexts"
import { m } from "@/paraglide/messages"

export const Route = createFileRoute("/admin/agents/$agentId/contexts/$contextId")({
  component: One,
  // The step whose request is shown, what is read of that, and what the list was
  // narrowed to.
  validateSearch: ({
    step,
    item,
    conversation,
  }: Record<string, unknown>): {
    step?: number
    item?: number | string
    conversation?: string
  } => ({
    ...(((Number.isSafeInteger(item) && Number(item) > 0) ||
      (typeof item === "string" && /^[a-z]+$/.test(item))) && { item: item as number | string }),
    ...(Number.isSafeInteger(step) && Number(step) > 0 && { step: Number(step) }),
    ...(typeof conversation === "string" && conversation && { conversation }),
  }),
})

function One() {
  const { agentId, contextId } = Route.useParams()
  const { step, item, conversation } = Route.useSearch()
  const number = useContext(agentId, contextId).data?.context?.number
  return (
    <AgentPage
      id={agentId}
      about={number ? `${m.context_title()} #${number}` : m.context_title()}
      back="/admin/agents/$agentId/contexts"
      search={{ conversation }}
      columns
    >
      {(agent) => (
        <AgentContext
          key={contextId}
          agent={agent}
          id={contextId}
          step={step}
          item={item}
          conversation={conversation}
        />
      )}
    </AgentPage>
  )
}
