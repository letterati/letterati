import { createFileRoute } from "@tanstack/react-router"

import { CodingRoom } from "@/coding-room"
import { useAgents } from "@/lib/agents"
import { useRoom } from "@/lib/rooms"
import { Missing } from "@/missing"
import { RoomTalk } from "@/room"

export const Route = createFileRoute("/rooms/$roomId")({
  component: Page,
  // Where the pane covers the conversation, it is a page to go back from, and so is
  // that of a subagent.
  validateSearch: ({ pane, agent }: Record<string, unknown>): { pane?: true; agent?: string } =>
    typeof agent === "string" ? { agent } : pane === true ? { pane } : {},
})

function Page() {
  const { roomId } = Route.useParams()
  return <One key={roomId} id={roomId} />
}

function One({ id }: { id: string }) {
  const agents = useAgents()
  const found = useRoom(id)
  if (!agents || found === undefined) return null
  if (!found) return <Missing />
  // What one did that was taken out is still to be read.
  const { codingAgent, formerCodingAgents } = found.room
  return codingAgent || formerCodingAgents.length > 0 ? (
    <CodingRoom {...found} agents={agents} />
  ) : (
    <RoomTalk {...found} agents={agents} />
  )
}
