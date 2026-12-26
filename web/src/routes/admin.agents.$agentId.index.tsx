import { createFileRoute } from "@tanstack/react-router"

import { AgentPage } from "@/agent-page"
import { isParted } from "@/lib/agents"
import { usePlatforms } from "@/lib/im"
import { useReminders } from "@/lib/reminders"
import { AgentModels } from "@/models"
import { Card, Onward } from "@/page"
import { m } from "@/paraglide/messages"
import { Gone } from "@/pausing"

export const Route = createFileRoute("/admin/agents/$agentId/")({ component: One })

/** What there is to maintain about one agent. What is between the user and it has
 * a page beside their conversation. */
function One() {
  const { agentId } = Route.useParams()
  return (
    <AgentPage id={agentId}>
      {(agent) => (
        <>
          {isParted(agent) && <Gone agent={agent} />}
          <AgentModels agent={agent} />
          <Rest agentId={agentId} />
        </>
      )}
    </AgentPage>
  )
}

/** What has a page of its own. Of the memory not even a number is told: it is
 * the agent's, and nobody is to be led to look there. */
function Rest({ agentId }: { agentId: string }) {
  const platforms = usePlatforms(agentId).data?.platforms.filter((p) => p.account)
  const pending = useReminders(agentId).data?.pending.length
  return (
    <Card>
      <Onward to="/admin/agents/$agentId/im" label={m.im_title()}>
        {platforms && (platforms.map((p) => p.name).join(m.list_separator()) || m.agent_none())}
      </Onward>
      <Onward to="/admin/agents/$agentId/reminders" label={m.reminders_title()}>
        {pending !== undefined &&
          (pending > 0 ? m.reminders_count({ count: pending }) : m.agent_none())}
      </Onward>
      <Onward to="/admin/agents/$agentId/memory" label={m.memory_title()} />
      <Onward to="/admin/agents/$agentId/skills" label={m.skills_title()} />
      <Onward to="/admin/agents/$agentId/timeline" label={m.timeline_title()} />
    </Card>
  )
}
