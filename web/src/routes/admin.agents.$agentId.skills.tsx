import { createFileRoute } from "@tanstack/react-router"

import { AgentPage } from "@/agent-page"
import { AgentSkills } from "@/agent-skills"
import { counted } from "@/lib/counted"
import { m } from "@/paraglide/messages"

export const Route = createFileRoute("/admin/agents/$agentId/skills")({
  component: One,
  validateSearch: ({
    skill,
    version,
  }: Record<string, unknown>): { skill?: string; version?: number } => ({
    skill: typeof skill === "string" && skill ? skill : undefined,
    version: counted(version),
  }),
})

function One() {
  const { agentId } = Route.useParams()
  const { skill, version } = Route.useSearch()
  return (
    <AgentPage id={agentId} about={m.skills_title()} columns>
      {() => <AgentSkills key={agentId} agentId={agentId} chosen={skill} version={version} />}
    </AgentPage>
  )
}
