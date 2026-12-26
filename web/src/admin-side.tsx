import { Seal } from "@letterati/react"
import { Link } from "@tanstack/react-router"
import { cn } from "cn"
import { ArrowLeft, Box, HardDrive, Info, Plug } from "lucide-react"
import type { ReactNode } from "react"

import { isParted, useAgents } from "@/lib/agents"
import { portraitOf } from "@/lib/portrait"
import { m } from "@/paraglide/messages"
import { Away } from "@/pausing"
import { SideOf } from "@/side"
import { row } from "@/side-row"

const shared = [
  { to: "/admin/providers", icon: Plug, name: m.providers_title },
  { to: "/admin/models", icon: Box, name: m.models_title },
  { to: "/admin/spaces", icon: HardDrive, name: m.spaces_title },
  { to: "/admin/core", icon: Info, name: m.core_title },
] as const

/** First each agent, with all that is its own, and then what is there for all of
 * them. Those the user has parted from come behind the others: here one finds them
 * again. */
export function AdminSide() {
  const agents = useAgents()
  return (
    <SideOf
      label={m.nav_admin()}
      footer={
        <Link to="/" className={cn(row, "flex-1")}>
          <ArrowLeft className="size-4.25 text-muted-foreground" />
          <span className="truncate">{m.nav_front()}</span>
        </Link>
      }
    >
      <div className="grid grid-cols-[minmax(0,1fr)] gap-4">
        {!!agents?.length && (
          <Group title={m.agents_title()}>
            {[...agents.filter((a) => !isParted(a)), ...agents.filter(isParted)].map((agent) => (
              <Link
                key={agent.id}
                to="/admin/agents/$agentId"
                params={{ agentId: agent.id }}
                className={row}
              >
                <Seal {...portraitOf(agent)} size={24} />
                <span className="min-w-0 flex-1 truncate">{agent.name}</span>
                <Away agent={agent} />
              </Link>
            ))}
          </Group>
        )}
        <Group title={m.nav_shared()}>
          {shared.map(({ to, icon: Icon, name }) => (
            <Link key={to} to={to} className={row}>
              <span className="grid size-6 shrink-0 place-items-center text-muted-foreground">
                <Icon className="size-4.25" />
              </span>
              <span className="truncate">{name()}</span>
            </Link>
          ))}
        </Group>
      </div>
    </SideOf>
  )
}

const Group = ({ title, children }: { title: string; children: ReactNode }) => (
  <section aria-label={title} className="grid grid-cols-[minmax(0,1fr)] gap-px">
    <h2 className="label flex h-8 items-center pl-2 text-muted-foreground">{title}</h2>
    {children}
  </section>
)
