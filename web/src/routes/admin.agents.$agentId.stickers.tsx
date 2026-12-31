import { createFileRoute } from "@tanstack/react-router"

import { AgentPage } from "@/agent-page"
import { useColumns } from "@/columns"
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
  // Beside the others it is no page to go back from, and over them it is.
  const replace = useColumns() > 1
  return (
    <AgentPage id={agentId} about={m.stickers_title()} columns>
      {(agent) => (
        <Library
          agent={agent}
          opened={sticker}
          open={(id) =>
            void navigate({ search: id ? { sticker: id } : {}, replace, resetScroll: false })
          }
        />
      )}
    </AgentPage>
  )
}
