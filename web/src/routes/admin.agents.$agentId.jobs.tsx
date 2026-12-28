import { createFileRoute } from "@tanstack/react-router"

import { AgentJobs } from "@/agent-jobs"
import { AgentPage } from "@/agent-page"
import { isPurpose, type Purpose } from "@/lib/agent-jobs"
import { m } from "@/paraglide/messages"

export const Route = createFileRoute("/admin/agents/$agentId/jobs")({
  component: All,
  // Only those for one purpose.
  validateSearch: ({ purpose }: Record<string, unknown>): { purpose?: Purpose } =>
    isPurpose(purpose) ? { purpose } : {},
})

function All() {
  const { agentId } = Route.useParams()
  const { purpose } = Route.useSearch()
  return (
    <AgentPage id={agentId} about={m.jobs_title()}>
      {(agent) => <AgentJobs agent={agent} purpose={purpose} />}
    </AgentPage>
  )
}
