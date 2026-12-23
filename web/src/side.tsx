import { Logo, Seal } from "@letterati/react"
import { Link } from "@tanstack/react-router"
import { cn } from "cn"
import { Monitor, Moon, PenLine, Settings, Sun } from "lucide-react"

import { useAgents } from "@/lib/agents"
import { useCore } from "@/lib/core"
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
            className="text-muted-foreground hover:text-foreground"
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

const row =
  "ui flex min-w-0 items-center gap-2.5 px-2 outline-none hover:bg-foreground/5 focus-visible:ring-2 focus-visible:ring-ring"

/** The agent, or the letter that wakes one. */
function First() {
  const agents = useAgents()
  if (!agents) return null
  const agent = agents.find((a) => a.awake)
  return (
    <Link
      to="/"
      activeOptions={{ exact: true }}
      className={cn(row, "h-11 aria-[current=page]:bg-sidebar-accent")}
    >
      {agent ? (
        <Seal name={agent.name} hue={agent.hue} size={28} />
      ) : (
        <PenLine className="mx-1.5 size-4.25 text-muted-foreground" />
      )}
      <span className="truncate">{agent ? agent.name : m.nav_first_letter()}</span>
    </Link>
  )
}

export function Side() {
  const core = useCore()
  return (
    <nav
      aria-label={m.nav_label()}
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
      <div className="min-h-0 flex-1 overflow-y-auto px-2.5">
        <First />
      </div>
      {core.state === "lost" && (
        <output className="label px-4.5 py-2 text-stuck">{m.core_lost()}</output>
      )}
      <div className="flex items-center gap-1 border-t px-2.5 py-2">
        <Link
          to="/settings"
          className={cn(row, "h-8.5 flex-1 aria-[current=page]:bg-sidebar-accent")}
        >
          <Settings className="size-4.25 text-muted-foreground" />
          <span className="truncate">{m.nav_settings()}</span>
        </Link>
        <ThemeButton />
      </div>
    </nav>
  )
}
