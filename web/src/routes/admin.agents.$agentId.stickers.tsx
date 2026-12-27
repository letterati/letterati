import { createFileRoute } from "@tanstack/react-router"

import { AgentPage } from "@/agent-page"
import { Library } from "@/library"
import { m } from "@/paraglide/messages"

export const Route = createFileRoute("/admin/agents/$agentId/stickers")({
  component: One,
  validateSearch: ({ sticker }: Record<string, unknown>): { sticker?: string } =>
    typeof sticker === "string" ? { sticker } : {},
})

function One() {
  const { agentId } = Route.useParams()
  const { sticker } = Route.useSearch()
  const navigate = Route.useNavigate()
  return (
    <AgentPage id={agentId} about={m.stickers_title()}>
      {(agent) => (
        <Library
          agent={agent}
          opened={sticker}
          open={(id) => void navigate({ search: id ? { sticker: id } : {} })}
        />
      )}
    </AgentPage>
  )
}
