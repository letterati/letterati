import { createFileRoute } from "@tanstack/react-router"

import { AgentPage } from "@/agent-page"
import { Timeline } from "@/agent-timeline"
import { m } from "@/paraglide/messages"

/** What was chosen stands in the address, so that it is still there when one comes back. */
interface Search {
  /** The wake that is open, by the first of its entries. */
  wake?: number
  /** What is read of it. A link may name any entry, and no wake. */
  step?: number
  conversation?: string
  only?: number
  until?: number
}

const counted = (of: unknown) =>
  Number.isSafeInteger(of) && Number(of) > 0 ? Number(of) : undefined

export const Route = createFileRoute("/admin/agents/$agentId/timeline")({
  component: One,
  validateSearch: ({ wake, step, conversation, only, until }: Record<string, unknown>): Search => ({
    wake: counted(wake),
    step: counted(step),
    conversation: typeof conversation === "string" && conversation ? conversation : undefined,
    only: counted(only),
    until: counted(until),
  }),
})

function One() {
  const { agentId } = Route.useParams()
  const { conversation: conversationId, only, until, wake, step } = Route.useSearch()
  return (
    <AgentPage id={agentId} about={m.timeline_title()} columns>
      {(agent) => (
        <Timeline
          key={agentId}
          agent={agent}
          wake={wake}
          step={step}
          filter={{ conversationId, only, until }}
        />
      )}
    </AgentPage>
  )
}
