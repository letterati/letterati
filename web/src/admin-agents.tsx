import { Seal } from "@letterati/react"
import { Link } from "@tanstack/react-router"
import { cn } from "cn"
import { ChevronRight } from "lucide-react"

import { useAgents } from "@/lib/agents"
import { Card, lineOf, pressable, Page } from "@/page"
import { m } from "@/paraglide/messages"

/** The agents, each leading to its own page about the same thing. */
export function AdminAgents({
  title,
  to,
}: {
  title: string
  to:
    | "/admin/agents/$agentId"
    | "/admin/memory/$agentId"
    | "/admin/reminders/$agentId"
    | "/admin/im/$agentId"
}) {
  const agents = useAgents()
  return (
    <Page title={title} back="/admin">
      {agents?.length === 0 && <p className="ui text-muted-foreground">{m.admin_nobody()}</p>}
      {!!agents?.length && (
        <Card>
          {agents.map(({ id, name, hue, dormantSince }) => (
            <Link
              key={id}
              to={to}
              params={{ agentId: id }}
              className={cn(lineOf, pressable, "flex-nowrap")}
            >
              <span className="flex min-w-0 items-center gap-2.5">
                <Seal name={name} hue={hue} size={24} />
                <span className="truncate">{name}</span>
              </span>
              {dormantSince && (
                <span className="label ml-auto shrink-0 text-muted-foreground">
                  {m.agent_parted()}
                </span>
              )}
              <ChevronRight className="size-4 shrink-0 text-muted-foreground" />
            </Link>
          ))}
        </Card>
      )}
    </Page>
  )
}
