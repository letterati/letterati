import { createFileRoute } from "@tanstack/react-router"

import { AgentPage } from "@/agent-page"
import { m } from "@/paraglide/messages"
import { Timeline } from "@/timeline"

export const Route = createFileRoute("/admin/agents/$agentId/timeline")({
  component: One,
  // The step from which on it is to be read.
  validateSearch: ({ step }: Record<string, unknown>): { step?: number } =>
    Number.isSafeInteger(step) && Number(step) > 0 ? { step: Number(step) } : {},
})

function One() {
  const { agentId } = Route.useParams()
  const { step } = Route.useSearch()
  return (
    <AgentPage id={agentId} about={m.timeline_title()}>
      {(agent) => <Timeline key={`${agentId} ${step}`} agent={agent} step={step} />}
    </AgentPage>
  )
}
