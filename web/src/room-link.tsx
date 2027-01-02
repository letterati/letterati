import { Link } from "@tanstack/react-router"
import { MessageCircle } from "lucide-react"

import { Faces, faces } from "@/faces"
import { useAgents } from "@/lib/agents"
import { useAskedIn } from "@/lib/secrets"
import { m } from "@/paraglide/messages"
import { standing, State } from "@/side-row"
import type { Room } from "@rpc/letterati/v1/rooms_pb"

/** A room that somebody links by itself: what it is called now, who is there and how it
 * stands with them. */
export function RoomCard({ room }: { room: Room }) {
  const people = faces(room, useAgents() ?? [])
  const about = [
    room.archivedAt && m.room_link_archived(),
    people.map((p) => p.name).join(m.list_separator()),
  ].filter(Boolean)
  return (
    <Link
      to="/rooms/$roomId"
      params={{ roomId: room.id }}
      data-room=""
      className="flex min-h-11 w-80 max-w-full! items-center gap-3 border px-3 py-1.5 text-foreground! no-underline outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring [[data-room]+&]:-mt-1.5"
    >
      <Faces of={people} />
      <span className="min-w-0 flex-1">
        <span title={room.topic} className="ui block truncate">
          {room.topic}
        </span>
        {about.length > 0 && (
          <span className="caption block truncate text-muted-foreground">{about.join(" · ")}</span>
        )}
      </span>
      <State {...standing(room, useAskedIn())} />
    </Link>
  )
}

/** A room among words, by what it is called now. */
export const RoomName = ({ room }: { room: Room }) => (
  <Link
    to="/rooms/$roomId"
    params={{ roomId: room.id }}
    className="bg-muted box-decoration-clone px-1 py-0.5 text-primary no-underline hover:underline"
  >
    <MessageCircle aria-hidden className="mr-1 inline size-[0.9em] align-[-0.1em]" />
    {room.topic}
  </Link>
)
