import { Logo, Seal } from "@letterati/react"
import { Link } from "@tanstack/react-router"
import { cn } from "cn"
import { Monitor, Moon, Settings, Sun } from "lucide-react"
import type { ReactNode } from "react"

import type { Agent } from "@rpc/letterati/v1/agents_pb"

import { addressOf } from "@/lib/address"
import { isShown, standingOf, useAgents } from "@/lib/agents"
import { useCore } from "@/lib/core"
import { useNext } from "@/lib/draft"
import { type Theme, theme, themes } from "@/lib/look"
import { portraitOf } from "@/lib/portrait"
import { useAskedIn } from "@/lib/secrets"
import { m } from "@/paraglide/messages"
import { Away } from "@/pausing"
import { Rooms } from "@/side-rooms"
import { New, row, State } from "@/side-row"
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

function Agents() {
  const agents = useAgents()
  const next = useNext()
  const asked = useAskedIn()
  if (!agents) return null
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-px">
      {agents.filter(isShown).map((agent) => (
        <Row key={agent.id} agent={agent} asks={asked.has(agent.mainConversationId)} />
      ))}
      <Link to="/agents/$agentId" params={{ agentId: next }} className={row}>
        <New />
        <span className="truncate">{m.nav_new_agent()}</span>
      </Link>
    </div>
  )
}

function Row({ agent, asks }: { agent: Agent; asks: boolean }) {
  return (
    <Link to="/agents/$agentId" params={{ agentId: addressOf(agent) }} className={row}>
      <Seal {...portraitOf(agent)} size={24} />
      <span className="min-w-0 flex-1 truncate">{agent.name}</span>
      <Away agent={agent} />
      <State
        asks={asks}
        working={standingOf(agent) === "here" && !!agent.workingSince}
        stuck={!!agent.problem}
        unread={agent.unread}
      />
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
    <Rooms />
  </SideOf>
)

/** What stands beside the pages: the way to each of them. */
export function SideOf({
  label,
  title,
  footer,
  children,
}: {
  label: string
  /** Which part of Letterati this is, where that is not the front. */
  title?: string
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
        {title && <p className="label pt-1 text-muted-foreground">{title}</p>}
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
