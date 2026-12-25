import { Seal } from "@letterati/react"
import { Navigate } from "@tanstack/react-router"
import type { ReactNode } from "react"

import { useAgents } from "@/lib/agents"
import { Missing } from "@/missing"
import { Page } from "@/page"
import type { Agent } from "@rpc/letterati/v1/agents_pb"

/** The page of an agent, or one below it. Until the agent wakes there is
 * nothing to set but its letter. */
export function AgentPage({
  id,
  about,
  children,
}: {
  id: string
  /** What of the agent a page below its own is about. */
  about?: string
  children(agent: Agent): ReactNode
}) {
  const agents = useAgents()
  const agent = agents?.find((a) => a.id === id)
  if (!agents) return null
  if (!agent) return <Missing />
  if (!agent.awake) return <Navigate to="/agents/$agentId" params={{ agentId: id }} replace />
  return (
    <Page
      key={id}
      title={
        <>
          <Seal name={agent.name} hue={agent.hue} size={24} />
          <span className="truncate">{agent.name}</span>
          {about && <span className="shrink-0 text-muted-foreground">{about}</span>}
        </>
      }
      // Both addresses are of the same agent, whom the router fills in.
      back={about ? "/admin/agents/$agentId" : "/admin"}
      below={!!about}
    >
      <div className="grid grid-cols-[minmax(0,1fr)] gap-8">{children(agent)}</div>
    </Page>
  )
}
