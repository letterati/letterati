import { createFileRoute } from "@tanstack/react-router"

import { AgentPage } from "@/agent-page"
import { AgentSelf } from "@/agent-self"
import { usePlatforms } from "@/lib/im"
import { useReminders } from "@/lib/reminders"
import { useSpaces } from "@/lib/spaces"
import { AgentModel } from "@/models"
import { Card, Onward } from "@/page"
import { m } from "@/paraglide/messages"
import { Parting } from "@/parting"
import { GrantMode } from "@rpc/letterati/v1/spaces_pb"

export const Route = createFileRoute("/admin/agents/$agentId/")({ component: One })

/** All that is one agent's own: who it is, its model, the way to the rest, and
 * the way to part from it for a time. */
function One() {
  const { agentId } = Route.useParams()
  return (
    <AgentPage id={agentId}>
      {(agent) => (
        <>
          <AgentSelf agent={agent} />
          <AgentModel agent={agent} />
          <Rest agentId={agentId} />
          <Parting agent={agent} />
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
  const spaces = useSpaces().data?.spaces.flatMap(({ id, place, grants }) => {
    const grant = grants.find((g) => g.agentId === agentId)
    return grant ? [{ id, name: place!.name, alone: grant.mode === GrantMode.EXCLUSIVE }] : []
  })
  return (
    <Card>
      <Onward to="/admin/agents/$agentId/im" label={m.im_title()}>
        {platforms && (platforms.map((p) => p.name).join(m.list_separator()) || m.agent_none())}
      </Onward>
      {spaces?.map(({ id, name, alone }) => (
        <Onward
          key={id}
          to="/admin/spaces/$spaceId"
          params={{ spaceId: id }}
          label={m.coding_space()}
        >
          <span className="flex">
            <span className="truncate">{name}</span>
            <span className="shrink-0 whitespace-pre">
              {` · ${alone ? m.space_exclusive() : m.space_authorized()}`}
            </span>
          </span>
        </Onward>
      ))}
      {!spaces?.length && (
        <Onward to="/admin/spaces" label={m.spaces_title()}>
          {spaces && m.agent_none()}
        </Onward>
      )}
      <Onward to="/admin/agents/$agentId/reminders" label={m.reminders_title()}>
        {pending !== undefined &&
          (pending > 0 ? m.reminders_count({ count: pending }) : m.agent_none())}
      </Onward>
      <Onward to="/admin/agents/$agentId/memory" label={m.memory_title()} />
      <Onward to="/admin/agents/$agentId/timeline" label={m.timeline_title()} />
    </Card>
  )
}
