import { createFileRoute } from "@tanstack/react-router"

import { AgentPage } from "@/agent-page"
import { AgentSelf } from "@/agent-self"
import { SpacesPart } from "@/agent-spaces"
import { AgentAvatar } from "@/avatar"
import { ContactsPart } from "@/contacts"
import { FavoritesPart } from "@/favorites"
import { useAddressed } from "@/lib/addressed"
import { MessagingPart } from "@/messaging"
import { Card, Onward } from "@/page"
import { m } from "@/paraglide/messages"
import { Leaving } from "@/pausing"
import { PublicMemory } from "@/shared-memory"
import { VoicesPart } from "@/voices"
import { WakeRulesPart } from "@/wake-rules"

export const Route = createFileRoute("/agents/$agentId/profile")({
  component: One,
  /** The Space the page is opened to give. */
  validateSearch: ({ give }: Record<string, unknown>): { give?: string } =>
    typeof give === "string" ? { give } : {},
})

/** What is between the user and an agent: who it is, what it goes by everywhere, how it sounds, what it is given, where it
 * can be reached, and the ways to pause it and to say goodbye. */
function One() {
  const id = useAddressed(Route.useParams().agentId)
  const { give } = Route.useSearch()
  return (
    <AgentPage id={id} back="/agents/$agentId">
      {(agent) => (
        <>
          <AgentAvatar agent={agent} />
          <AgentSelf agent={agent} />
          <PublicMemory agent={agent} />
          <VoicesPart agent={agent} />
          <SpacesPart agent={agent} give={give} />
          <MessagingPart agent={agent} />
          <ContactsPart agent={agent} />
          <WakeRulesPart agent={agent} />
          <FavoritesPart agent={agent} />
          <Leaving agent={agent} />
          <Card>
            <Onward
              to="/admin/agents/$agentId"
              params={{ agentId: agent.id }}
              label={m.nav_admin()}
            />
          </Card>
        </>
      )}
    </AgentPage>
  )
}
