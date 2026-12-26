import { Seal } from "@letterati/react"
import { cn } from "cn"
import { type ReactNode, useState } from "react"

import { type CodingOpening, useCodingOpening } from "@/coding-opening"
import { vendors } from "@/lib/coding"
import type { Joining } from "@/lib/joining"
import { comers, mayJoin } from "@/lib/members"
import { named, type Person } from "@/lib/mention"
import { portraitOf } from "@/lib/portrait"
import { useSpaces } from "@/lib/spaces"
import { uuid } from "@/lib/uuid"
import { useWords } from "@/lib/words"
import { m } from "@/paraglide/messages"
import type { Agent } from "@rpc/letterati/v1/agents_pb"
import type { Room } from "@rpc/letterati/v1/rooms_pb"

/** Those who can be brought into a room by naming them there. */
export interface Comers {
  who: Person[]
  /** Whether all of them can come, together with whoever is there. */
  together(those: Person[]): boolean
  /** Who comes with what is written now, and what a coding agent begins with. */
  row: ReactNode
  /** What it takes to bring them. Nothing when something keeps them from coming, which
   * the row says. */
  take(those: Person[]): Joining | undefined
}

/** Who can come into a room with the words of a draft, given those who are there. */
export function useComers(room: Room, draft: string, people: Person[], agents: Agent[]): Comers {
  /** Somebody tried to send it before a coding agent could come. */
  const [tried, setTried] = useState(false)
  const who = comers(room, agents, useSpaces().data?.spaces)
  const { joins } = named(useWords(draft), [...people, ...who])
  const together = (those: Person[]) => mayJoin(room, those)
  const program = joins.find((p) => p.id in vendors)
  // Only a Space that is still there says where a coding agent works.
  const place = room.place?.spaceId ? room.place : undefined
  const opening = useCodingOpening(
    together(joins) ? program?.id : undefined,
    () => setTried(false),
    place,
  )
  return {
    who,
    together,
    row: joins.length > 0 && together(joins) && (
      <Joins who={joins} opening={opening} once={!place} tried={tried} />
    ),
    take(those) {
      const joining: Joining = {
        agents: those.filter((p) => !(p.id in vendors)).map((p) => p.id),
      }
      if (!opening) return joining
      const { work } = opening.take()
      setTried(!work)
      return work && { ...joining, coding: { ...work, id: uuid() } }
    },
  }
}

/** Who comes with the words, over the place where they are written. */
function Joins({
  who,
  opening,
  once,
  tried,
}: {
  who: Person[]
  opening?: CodingOpening
  /** The room gets its place with it. */
  once: boolean
  tried: boolean
}) {
  const names = who.map((p) => p.name).join(m.list_separator())
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] pb-1">
      <div className="flex min-h-8 flex-wrap items-center gap-x-1 max-md:min-h-11">
        <span className="ui mr-1 flex min-w-0 items-center gap-2">
          {who.map((p) => (
            <Seal key={p.id} {...portraitOf(p)} size={20} />
          ))}
          <span className="truncate">{m.room_joins({ names })}</span>
        </span>
        {opening?.tools}
      </div>
      {opening && (!opening.clear || once) && (
        <output
          className={cn(
            "caption text-pretty wrap-anywhere",
            tried && !opening.clear ? "text-stuck" : "text-muted-foreground",
          )}
        >
          {opening.clear ? m.room_place_once() : opening.where}
        </output>
      )}
    </div>
  )
}
