import { Seal } from "@letterati/react"
import { createFileRoute } from "@tanstack/react-router"

import { useAgents } from "@/lib/agents"
import { usePlatforms } from "@/lib/im"
import { PlatformPart, WherePart } from "@/messaging"
import { Missing } from "@/missing"
import { Page } from "@/page"
import { m } from "@/paraglide/messages"

export const Route = createFileRoute("/admin/im/$agentId")({ component: One })

/** Where an agent can be reached besides here. */
function One() {
  const { agentId } = Route.useParams()
  const agents = useAgents()
  const agent = agents?.find((a) => a.id === agentId)
  const { data, error } = usePlatforms(agentId)
  if (!agents) return null
  if (!agent) return <Missing />
  const { name } = agent
  return (
    <Page
      key={agentId}
      title={
        <>
          <Seal name={name} hue={agent.hue} size={24} />
          <span className="truncate">{name}</span>
        </>
      }
      back="/admin/im"
      below
    >
      {error && !data && <p className="ui text-stuck">{m.reminders_failed()}</p>}
      {data && (
        <div className="grid grid-cols-[minmax(0,1fr)] gap-8">
          <p className="ui max-w-prose text-pretty">
            {agent.awake ? m.im_about({ name }) : m.im_asleep({ name })}
          </p>
          {agent.awake && (
            <>
              {data.platforms.map((one) => (
                <PlatformPart key={one.id} agent={agent} platform={one} />
              ))}
              <WherePart agent={agent} all={data} />
            </>
          )}
        </div>
      )}
    </Page>
  )
}
