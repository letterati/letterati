import { createFileRoute } from "@tanstack/react-router"

import { useAgents } from "@/lib/agents"
import { isPurpose, type Purpose } from "@/lib/model-calls"
import { ModelCalls } from "@/model-calls"
import { OneOf } from "@/one-of"
import { Page } from "@/page"
import { m } from "@/paraglide/messages"

export const Route = createFileRoute("/admin/calls")({
  component: All,
  // Only those of one agent, and only those for one purpose.
  validateSearch: ({
    agent,
    purpose,
  }: Record<string, unknown>): { agent?: string; purpose?: Purpose } => ({
    ...(typeof agent === "string" && { agent }),
    ...(isPurpose(purpose) && { purpose }),
  }),
})

/** Stands for no agent in particular; no id is that. */
const all = "all"

function All() {
  const { agent, purpose } = Route.useSearch()
  const navigate = Route.useNavigate()
  const agents = useAgents()
  if (!agents) return null
  // An address may name anybody.
  const one = agents.find((a) => a.id === agent)?.id
  return (
    <Page title={m.calls_title()} back="/admin">
      <div className="grid grid-cols-[minmax(0,1fr)] gap-8">
        {agents.length > 0 && (
          <div className="-mx-2 -mb-4 flex">
            <OneOf
              label={m.calls_agent()}
              value={one ?? all}
              choices={[
                [all, m.calls_everybody()],
                ...agents.map((a): [string, string] => [a.id, a.name]),
              ]}
              choose={(to) =>
                void navigate({
                  search: { agent: to === all ? undefined : to, purpose },
                  replace: true,
                })
              }
            />
          </div>
        )}
        <ModelCalls
          agentId={one}
          purpose={purpose}
          choose={(to) => void navigate({ search: { agent: one, purpose: to }, replace: true })}
        />
      </div>
    </Page>
  )
}
