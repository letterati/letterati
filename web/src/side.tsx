import { Logo } from "@letterati/react"
import { Link } from "@tanstack/react-router"
import { Monitor, Moon, Settings, Sun } from "lucide-react"

import { useCore } from "@/lib/core"
import { type Theme, theme, themes } from "@/lib/look"
import { NoAgent } from "@/no-agent"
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
      {/* On a phone the list is the whole home page. */}
      <div className="min-h-0 flex-1 overflow-y-auto">
        <div className="h-full md:hidden">
          <NoAgent />
        </div>
      </div>
      {core.state === "lost" && (
        <output className="label px-4.5 py-2 text-stuck">{m.core_lost()}</output>
      )}
      <div className="flex items-center gap-1 border-t px-2.5 py-2">
        <Link
          to="/settings"
          className="ui flex h-8.5 min-w-0 flex-1 items-center gap-2.5 px-2 outline-none hover:bg-foreground/5 focus-visible:ring-2 focus-visible:ring-ring aria-[current=page]:bg-sidebar-accent max-md:h-11.5"
        >
          <Settings className="size-4.25 text-muted-foreground" />
          <span className="truncate">{m.nav_settings()}</span>
        </Link>
        <ThemeButton />
      </div>
    </nav>
  )
}
