import { useMutation } from "@tanstack/react-query"
import { createFileRoute } from "@tanstack/react-router"

import type { Agent } from "@rpc/letterati/v1/agents_pb"

import { AgentPage } from "@/agent-page"
import { isParted, setLanguage } from "@/lib/agents"
import { usePlatforms } from "@/lib/im"
import { useReminders } from "@/lib/reminders"
import { AgentModels, Why } from "@/models"
import { languages, Options } from "@/options"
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
          <Instructions agent={agent} />
          <Rest agentId={agentId} />
        </>
      )}
    </AgentPage>
  )
}

/** The language of its instructions. That of the pages is in the settings, and
 * neither follows the other. */
function Instructions({ agent }: { agent: Agent }) {
  const set = useMutation({ mutationFn: (to: string) => setLanguage(agent.id, to) })
  return (
    <Card>
      <div className="ui flex min-h-13 flex-wrap items-center justify-between gap-x-4 gap-y-2 px-4.5 py-2">
        <h2 className="ui">{m.agent_language()}</h2>
        <Options
          label={m.agent_language()}
          value={set.isPending ? set.variables : agent.language}
          options={languages}
          onChange={(next) => set.isPending || set.mutate(next)}
        />
      </div>
      <p className="remark px-4.5 pb-3 text-pretty text-muted-foreground">
        {m.agent_language_note()}
      </p>
      {set.error && (
        <div className="px-4.5 pb-3">
          <Why reason={{ text: m.models_failed() }} />
        </div>
      )}
    </Card>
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
      <Onward to="/admin/agents/$agentId/stickers" label={m.stickers_title()} />
      <Onward to="/admin/agents/$agentId/timeline" label={m.timeline_title()} />
      <Onward to="/admin/agents/$agentId/contexts" label={m.contexts_title()} />
      <Onward to="/admin/agents/$agentId/calls" label={m.calls_title()} />
    </Card>
  )
}
