import { createFileRoute } from "@tanstack/react-router"

import { AgentDrive } from "@/agent-drive"
import { AgentPage } from "@/agent-page"
import { m } from "@/paraglide/messages"

export const Route = createFileRoute("/admin/agents/$agentId/drive")({
  component: One,
  validateSearch: ({ file }: Record<string, unknown>): { file?: string } => ({
    file: typeof file === "string" && file ? file : undefined,
  }),
})

function One() {
  const { agentId } = Route.useParams()
  const { file } = Route.useSearch()
  return (
    <AgentPage id={agentId} about={m.drive_title()} columns>
      {() => <AgentDrive key={agentId} agentId={agentId} chosen={file} />}
    </AgentPage>
  )
}
