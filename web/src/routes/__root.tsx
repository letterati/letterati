import { createRootRoute, Outlet, useLocation, useParams } from "@tanstack/react-router"
import { useEffect } from "react"

import { Frame } from "@/frame"
import { agentAt } from "@/lib/address"
import { useAgents } from "@/lib/agents"
import { useCore } from "@/lib/core"
import { useNext } from "@/lib/draft"
import { remember } from "@/lib/front"
import { useMeeting } from "@/lib/talk"
import { Login } from "@/login"
import { Missing } from "@/missing"
import { Side } from "@/side"
import { Unreached } from "@/unreached"

export const Route = createRootRoute({ component: Shell, notFoundComponent: Missing })

function Shell() {
  const { state } = useCore()
  const admin = useLocation({ select: (l) => /^\/admin(\/|$)/.test(l.pathname) })
  // Until the core has answered, nobody knows which page this is.
  if (state === "connecting") return null
  if (state === "unreached") return <Unreached />
  if (state === "logged-out") return <Login />
  return admin ? <Outlet /> : <Front />
}

/** The only letter there is, and what its agent answers, have the page to
 * themselves. */
function Front() {
  const at = useLocation()
  useEffect(() => remember(at), [at])
  const home = at.pathname === "/"
  const alone = useAlone(home)
  return (
    <Frame side={!alone && <Side />} listed={home}>
      <Outlet />
    </Frame>
  )
}

function useAlone(home: boolean) {
  const agents = useAgents()
  const next = useNext()
  const { agentId } = useParams({ strict: false })
  const agent = home ? agents?.[0] : agents && agentAt(agents, agentId ?? "")
  const meeting = useMeeting(agent)
  if (!home && !agentId) return false
  // Until that is known, there is no list that may have to go again.
  if (!agents) return true
  if (!home && !agent && agentId !== next) return false
  return meeting !== false && agents.every((a) => a === agent)
}
