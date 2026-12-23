import { createFileRoute } from "@tanstack/react-router"

import { Chat } from "@/chat"
import { FirstLetter } from "@/first-letter"
import { useAgents } from "@/lib/agents"
import { useMeeting } from "@/lib/talk"

export const Route = createFileRoute("/")({ component: Home })

function Home() {
  const agent = useAgents()?.[0]
  const meeting = useMeeting()
  if (meeting === undefined) return null
  return meeting || !agent ? <FirstLetter /> : <Chat agent={agent} />
}
