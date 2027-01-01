import { createFileRoute, Navigate } from "@tanstack/react-router"

import { Before } from "@/before"
import { lastOpened, useAgents } from "@/lib/agents"
import { usePhone } from "@/lib/look"
import { useRooms } from "@/lib/rooms"
import { useMeeting } from "@/lib/talk"
import { Side } from "@/side"

export const Route = createFileRoute("/")({ component: Home })

/** On a phone the list of agents; elsewhere that stands beside every page, and
 * this leads to one of them. As long as there is none, it is made ready for the first. */
function Home() {
  const agents = useAgents()
  const phone = usePhone()
  const rooms = useRooms()
  const meeting = useMeeting(agents?.[0])
  if (!agents || meeting === undefined) return null
  // With one letter alone there is nothing to choose from yet.
  if (phone && (agents.length > 1 || !meeting || rooms?.length)) return <Side />
  const last = lastOpened(agents)
  return last ? (
    <Navigate to="/agents/$agentId" params={{ agentId: last.id }} replace />
  ) : (
    <Before />
  )
}
