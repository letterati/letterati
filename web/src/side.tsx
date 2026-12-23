import { Logo, Seal } from "@letterati/react"
import { Link } from "@tanstack/react-router"
import { cn } from "cn"
import { Monitor, Moon, Plus, Settings, Sun } from "lucide-react"
import type { ReactNode } from "react"

import type { Agent } from "@rpc/letterati/v1/agents_pb"

import { useAgents } from "@/lib/agents"
import { useCore } from "@/lib/core"
import { useNext } from "@/lib/draft"
import { type Theme, theme, themes } from "@/lib/look"
import { m } from "@/paraglide/messages"
import { Button } from "@/ui/button"
import { Tooltip, TooltipContent, TooltipTrigger } from "@/ui/tooltip"

const icons = { system: Monitor, day: Sun, night: Moon }
export const themeNames: Record<Theme, () => string> = {
  system: m.theme_system,
  day: m.theme_day,
  night: m.theme_night,
}

function ThemeButton() {
  const now = theme.use()
  const Icon = icons[now]
  const label = `${m.settings_appearance()}: ${themeNames[now]()}`
  return (
    <Tooltip>
      <TooltipTrigger
        render={
          <Button
            variant="ghost"
            size="icon"
            aria-label={label}
            className="text-muted-foreground hover:text-foreground max-md:size-11"
            onClick={() => theme.set(themes[(themes.indexOf(now) + 1) % themes.length]!)}
          />
        }
      >
        <Icon />
      </TooltipTrigger>
      <TooltipContent>{label}</TooltipContent>
    </Tooltip>
  )
}

/** A row of a side. */
export const row =
  "ui relative flex h-8.5 min-w-0 items-center gap-2.5 px-2 outline-none hover:bg-foreground/5 focus-visible:ring-2 focus-visible:ring-ring aria-[current=page]:bg-sidebar-accent max-md:h-11.5 pointer-coarse:h-11.5"

function Agents() {
  const agents = useAgents()
  const next = useNext()
  if (!agents) return null
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-px">
      {agents.map((agent) => (
        <Row key={agent.id} agent={agent} />
      ))}
      <Link to="/agents/$agentId" params={{ agentId: next }} className={row}>
        <span className="grid size-6 shrink-0 place-items-center rounded-full border border-dashed border-input text-muted-foreground">
          <Plus className="size-4.25" />
        </span>
        <span className="truncate">{m.nav_new_agent()}</span>
      </Link>
    </div>
  )
}

function Row({ agent }: { agent: Agent }) {
  return (
    <Link to="/agents/$agentId" params={{ agentId: agent.id }} className={row}>
      <Seal name={agent.name} hue={agent.hue} size={24} />
      <span className="min-w-0 flex-1 truncate">{agent.name}</span>
      {agent.workingSince ? (
        <span className="mr-1 size-2 shrink-0 rounded-full bg-working">
          <span className="sr-only">{m.nav_working()}</span>
        </span>
      ) : (
        agent.problem && <span className="caption shrink-0 text-stuck">{m.nav_stuck()}</span>
      )}
      {agent.unread > 0 && (
        <span className="caption min-w-4.5 shrink-0 rounded-full bg-primary px-1 py-px text-center font-semibold text-primary-foreground tabular-nums">
          <span aria-hidden>{agent.unread}</span>
          <span className="sr-only">{m.nav_unread({ count: agent.unread })}</span>
        </span>
      )}
    </Link>
  )
}

export const Side = () => (
  <SideOf
    label={m.nav_label()}
    footer={
      <Link to="/settings" className={cn(row, "flex-1")}>
        <Settings className="size-4.25 text-muted-foreground" />
        <span className="truncate">{m.nav_settings()}</span>
      </Link>
    }
  >
    <Agents />
  </SideOf>
)

/** What stands beside the pages: the way to each of them. */
export function SideOf({
  label,
  footer,
  children,
}: {
  label: string
  /** The way elsewhere. */
  footer: ReactNode
  children: ReactNode
}) {
  const core = useCore()
  return (
    <nav
      aria-label={label}
      className="flex h-full min-h-0 flex-col bg-sidebar text-sidebar-foreground"
    >
      <div className="px-4.5 pt-4.5 pb-3.5">
        <Link
          to="/"
          className="inline-flex outline-none focus-visible:ring-2 focus-visible:ring-ring"
        >
          <Logo kind="lockup" height={26} dot={false} />
        </Link>
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto px-2.5">{children}</div>
      {core.state === "lost" && (
        <output className="label px-4.5 py-2 text-stuck">{m.core_lost()}</output>
      )}
      <div className="flex items-center gap-1 border-t px-2.5 py-2">
        {footer}
        <ThemeButton />
      </div>
    </nav>
  )
}
