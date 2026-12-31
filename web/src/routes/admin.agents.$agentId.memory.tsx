import { createFileRoute } from "@tanstack/react-router"

import { AgentMemory } from "@/agent-memory"
import { AgentPage } from "@/agent-page"
import { counted } from "@/lib/counted"
import { m } from "@/paraglide/messages"

export const Route = createFileRoute("/admin/agents/$agentId/memory")({
  component: One,
  validateSearch: ({
    of,
    version,
  }: Record<string, unknown>): { of?: string; version?: number } => ({
    of: typeof of === "string" && of ? of : undefined,
    version: counted(version),
  }),
})

function One() {
  const { agentId } = Route.useParams()
  const { of, version } = Route.useSearch()
  return (
    <AgentPage id={agentId} about={m.memory_title()} columns>
      {() => <AgentMemory key={agentId} agentId={agentId} chosen={of} version={version} />}
    </AgentPage>
  )
}
