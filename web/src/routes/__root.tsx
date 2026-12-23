import { createRootRoute, Outlet, useLocation, useParams } from "@tanstack/react-router"
import { cn } from "cn"

import { useAgents } from "@/lib/agents"
import { useCore } from "@/lib/core"
import { useNext } from "@/lib/draft"
import { useMeeting } from "@/lib/talk"
import { Login } from "@/login"
import { Missing } from "@/missing"
import { m } from "@/paraglide/messages"
import { Side } from "@/side"

export const Route = createRootRoute({ component: Shell, notFoundComponent: Missing })

function Shell() {
  const { state } = useCore()
  // Until the core has answered, nobody knows which page this is.
  if (state === "connecting") return null
  if (state === "logged-out") return <Login />
  return <Pages lost={state === "lost"} />
}

/** The only letter there is, and what its agent answers, have the page to
 * themselves. On a phone so has every page, and the list of agents is one. */
function Pages({ lost }: { lost: boolean }) {
  const home = useLocation({ select: (l) => l.pathname === "/" })
  const alone = useAlone(home)
  return (
    <div
      className={cn(
        "relative grid h-dvh grid-cols-[minmax(0,1fr)]",
        !alone && "md:grid-cols-[256px_minmax(0,1fr)]",
      )}
    >
      {!alone && (
        <div className="min-h-0 max-md:hidden">
          <Side />
        </div>
      )}
      <main className={cn("min-h-0 min-w-0", !alone && "md:border-l")}>
        <Outlet />
      </main>
      {/* The list says so itself. */}
      {lost && (alone || !home) && (
        <output
          className={cn(
            "label absolute bottom-3 left-1/2 z-20 -translate-x-1/2 border bg-card px-3 py-1.5 text-stuck",
            !alone && "md:hidden",
          )}
        >
          {m.core_lost()}
        </output>
      )}
    </div>
  )
}

function useAlone(home: boolean) {
  const agents = useAgents()
  const next = useNext()
  const { agentId } = useParams({ strict: false })
  const agent = home ? agents?.[0] : agents?.find((a) => a.id === agentId)
  const meeting = useMeeting(agent)
  if (!home && !agentId) return false
  // Until that is known, there is no list that may have to go again.
  if (!agents) return true
  if (!home && !agent && agentId !== next) return false
  return meeting !== false && agents.every((a) => a === agent)
}
