import { createFileRoute, Navigate } from "@tanstack/react-router"
import { useEffect, useState } from "react"

import { Chat } from "@/chat"
import { FirstLetter } from "@/first-letter"
import { opened, useAgents } from "@/lib/agents"
import { useNext } from "@/lib/draft"
import { useMeeting } from "@/lib/talk"
import { Missing } from "@/missing"

export const Route = createFileRoute("/agents/$agentId/")({ component: Page })

function Page() {
  const { agentId } = Route.useParams()
  return <One key={agentId} id={agentId} />
}

/** An agent, or the letter that is to wake it. The letter has the id its
 * agent will have, so the page stays the same one when it is sent. */
function One({ id }: { id: string }) {
  const agents = useAgents()
  const agent = agents?.find((a) => a.id === id)
  const meeting = useMeeting(agent)
  const next = useNext()
  const [was, setWas] = useState(false)
  if (agent && !was) setWas(true)

  const there = !!agent
  useEffect(() => {
    if (there) opened(id)
  }, [id, there])

  if (!agents || meeting === undefined) return null
  // Its letter was taken back, here or elsewhere.
  if (!agent && was) return <Navigate to="/" replace />
  if (!agent && id !== next) return <Missing />
  return meeting || !agent ? <FirstLetter id={id} agents={agents} /> : <Chat agent={agent} />
}
