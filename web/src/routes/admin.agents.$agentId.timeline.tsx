import { createFileRoute } from "@tanstack/react-router"

import { AgentPage } from "@/agent-page"
import { m } from "@/paraglide/messages"
import { Timeline } from "@/timeline"

/** What was chosen stands in the address, so that it is still there when one comes back. */
interface Search {
  /** The step from which on it is to be read. */
  step?: number
  conversation?: string
  kind?: number
  until?: number
}

const counted = (of: unknown) =>
  Number.isSafeInteger(of) && Number(of) > 0 ? Number(of) : undefined

export const Route = createFileRoute("/admin/agents/$agentId/timeline")({
  component: One,
  validateSearch: ({ step, conversation, kind, until }: Record<string, unknown>): Search => ({
    step: counted(step),
    conversation: typeof conversation === "string" && conversation ? conversation : undefined,
    kind: counted(kind),
    until: counted(until),
  }),
})

function One() {
  const { agentId } = Route.useParams()
  const { conversation: conversationId, ...rest } = Route.useSearch()
  const navigate = Route.useNavigate()
  return (
    <AgentPage id={agentId} about={m.timeline_title()}>
      {(agent) => (
        <Timeline
          key={agentId}
          agent={agent}
          filter={{ conversationId, ...rest }}
          change={({ conversationId: conversation, ...to }) =>
            void navigate({ search: { conversation, ...to }, replace: true })
          }
        />
      )}
    </AgentPage>
  )
}
