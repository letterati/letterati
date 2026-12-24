import { createFileRoute } from "@tanstack/react-router"

import { CodingRoom } from "@/coding-room"
import { useAgents } from "@/lib/agents"
import { useRoom } from "@/lib/rooms"
import { Missing } from "@/missing"
import { RoomTalk } from "@/room"

export const Route = createFileRoute("/rooms/$roomId")({ component: Page })

function Page() {
  const { roomId } = Route.useParams()
  return <One key={roomId} id={roomId} />
}

function One({ id }: { id: string }) {
  const agents = useAgents()
  const found = useRoom(id)
  if (!agents || found === undefined) return null
  if (!found) return <Missing />
  const coding = found.room.codingAgent
  return coding ? (
    <CodingRoom {...found} coding={coding} agents={agents} />
  ) : (
    <RoomTalk {...found} agents={agents} />
  )
}
