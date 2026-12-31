import { Seal } from "@letterati/react"
import { type LinkProps, Navigate } from "@tanstack/react-router"
import type { ReactNode } from "react"

import { useAgents } from "@/lib/agents"
import { portraitOf } from "@/lib/portrait"
import { Missing } from "@/missing"
import { Page } from "@/page"
import type { Agent } from "@rpc/letterati/v1/agents_pb"

/** A page of an agent, on either side. Until the agent wakes there is nothing to
 * set but its letter. */
export function AgentPage({
  id,
  about,
  back = about ? "/admin/agents/$agentId" : "/admin",
  search,
  columns,
  children,
}: {
  id: string
  /** What of the agent a page below its own is about. */
  about?: string
  /** An address of the same agent needs no more: the router fills it in. */
  back?: LinkProps["to"]
  /** What was chosen on the page it leads back to. */
  search?: Record<string, unknown>
  /** As of `Page`. */
  columns?: boolean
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
          <Seal {...portraitOf(agent)} size={24} />
          <span className="truncate">{agent.name}</span>
          {about && <span className="shrink-0 text-muted-foreground">{about}</span>}
        </>
      }
      back={back}
      search={search}
      columns={columns}
      // The side leads to its pages, too.
      below={back !== "/admin" && back !== "/admin/agents/$agentId"}
    >
      {columns ? (
        children(agent)
      ) : (
        <div className="grid grid-cols-[minmax(0,1fr)] gap-8">{children(agent)}</div>
      )}
    </Page>
  )
}
