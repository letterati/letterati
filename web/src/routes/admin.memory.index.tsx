import { Seal } from "@letterati/react"
import { createFileRoute, Link } from "@tanstack/react-router"
import { cn } from "cn"
import { ChevronRight } from "lucide-react"

import { useAgents } from "@/lib/agents"
import { Card, lineOf, pressable, Page } from "@/page"
import { m } from "@/paraglide/messages"

export const Route = createFileRoute("/admin/memory/")({ component: Agents })

function Agents() {
  const agents = useAgents()
  return (
    <Page title={m.memory_title()} back="/admin">
      {agents?.length === 0 && <p className="ui text-muted-foreground">{m.memory_nobody()}</p>}
      {!!agents?.length && (
        <Card>
          {agents.map(({ id, name, hue }) => (
            <Link
              key={id}
              to="/admin/memory/$agentId"
              params={{ agentId: id }}
              className={cn(lineOf, pressable, "flex-nowrap")}
            >
              <span className="flex min-w-0 items-center gap-2.5">
                <Seal name={name} hue={hue} size={24} />
                <span className="truncate">{name}</span>
              </span>
              <ChevronRight className="size-4 shrink-0 text-muted-foreground" />
            </Link>
          ))}
        </Card>
      )}
    </Page>
  )
}
