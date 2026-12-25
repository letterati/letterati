import { createFileRoute } from "@tanstack/react-router"

import { AgentPage } from "@/agent-page"
import { AgentSelf } from "@/agent-self"
import { SpacesPart } from "@/agent-spaces"
import { MessagingPart } from "@/messaging"
import { Parting } from "@/parting"

export const Route = createFileRoute("/agents/$agentId/profile")({
  component: One,
  /** The Space the page is opened to give. */
  validateSearch: ({ give }: Record<string, unknown>): { give?: string } =>
    typeof give === "string" ? { give } : {},
})

/** What is between the user and an agent: who it is, what it is given, where it
 * can be reached, and the way to part from it for a time. */
function One() {
  const { agentId } = Route.useParams()
  const { give } = Route.useSearch()
  return (
    <AgentPage id={agentId} back="/agents/$agentId">
      {(agent) => (
        <>
          <AgentSelf agent={agent} />
          <SpacesPart agent={agent} give={give} />
          <MessagingPart agent={agent} />
          <Parting agent={agent} />
        </>
      )}
    </AgentPage>
  )
}
