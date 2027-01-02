import { Link, useParams } from "@tanstack/react-router"
import { cn } from "cn"
import { Archive, ChevronRight, Plus } from "lucide-react"
import { type ReactNode, useId, useState } from "react"

import { Faces, faces } from "@/faces"
import { isHere, useAgents } from "@/lib/agents"
import { nameOf, offered } from "@/lib/coding"
import { leave, wasLeft } from "@/lib/archived"
import { useFold } from "@/lib/folds"
import { type Directory, listed, newest } from "@/lib/room-list"
import { useArchivedStanding, useRooms } from "@/lib/rooms"
import { useAskedIn } from "@/lib/secrets"
import { useSpaces } from "@/lib/spaces"
import { m } from "@/paraglide/messages"
import { ActionRow } from "@/room-actions"
import { New, row, standing, State } from "@/side-row"
import type { Agent } from "@rpc/letterati/v1/agents_pb"
import type { Room } from "@rpc/letterati/v1/rooms_pb"
import { buttonVariants } from "@/ui/button"
import { Tooltip, TooltipContent, TooltipTrigger } from "@/ui/tooltip"

const list = "mt-4 grid grid-cols-[minmax(0,1fr)] gap-px"
const heading = "flex h-8 items-center justify-between text-muted-foreground max-md:h-11"
const tool = cn(
  buttonVariants({ variant: "ghost", size: "icon-sm" }),
  "relative text-muted-foreground hover:text-foreground max-md:size-11 pointer-coarse:size-11",
)

/** The rooms: those the user has pinned, those without a directory, and the others by
 * theirs. Nobody can be brought into one before an agent has answered, but a coding agent
 * needs no more than a machine to work on. */
export function Rooms() {
  const rooms = useRooms()
  const agents = useAgents()
  const spaces = useSpaces().data?.spaces
  if (!rooms || !agents) return null
  if (!rooms.length && !spaces?.length && !agents.some(isHere)) return null
  const { pinned, loose, directories } = listed(rooms)
  // In an agent's own Space only that agent opens one.
  const open = offered(spaces ?? [])
  const draw = (room: Room) => <RoomRow key={room.id} room={room} agents={agents} />
  return (
    <>
      {pinned.length > 0 && (
        <section aria-label={m.nav_pinned()} className={list}>
          <div className={cn(heading, "pl-2")}>
            <h2 className="label">{m.nav_pinned()}</h2>
          </div>
          {pinned.map(draw)}
        </section>
      )}
      <section aria-label={m.nav_rooms()} className={list}>
        <div className={cn(heading, "pl-2")}>
          <h2 className="label">{m.nav_rooms()}</h2>
          <ToArchived />
        </div>
        <Newest rooms={loose} draw={draw} />
        <Link to="/rooms/new" className={row}>
          <New />
          <span className="truncate">{m.nav_new_room()}</span>
        </Link>
      </section>
      {directories.map((one) => (
        <Group key={one.key} of={one} opens={open.some((s) => s.id === one.spaceId)}>
          <Newest rooms={one.rooms} draw={draw} />
        </Group>
      ))}
    </>
  )
}

/** The newest rooms of a group, with those where something goes on or that one is in, and
 * a line for the others. */
function Newest({ rooms, draw }: { rooms: Room[]; draw(room: Room): ReactNode }) {
  const { roomId } = useParams({ strict: false })
  const asked = useAskedIn()
  const [all, setAll] = useState(false)
  // One that was shown stays, so that nothing moves away from under the pointer as soon
  // as it is read or its work is done.
  const [seen, setSeen] = useState<string[]>([])
  const now = rooms.filter((room) => {
    const { working, waiting, asks, stuck, unread } = standing(room, asked)
    return working || waiting || asks || stuck || unread > 0 || room.id === roomId
  })
  if (now.some(({ id }) => !seen.includes(id)))
    setSeen([...new Set([...seen, ...now.map(({ id }) => id)])])
  const shown = newest(rooms, ({ id }) => seen.includes(id))
  const others = rooms.length - shown.length
  return (
    <>
      {(all ? rooms : shown).map(draw)}
      {others > 0 && (
        <button
          type="button"
          aria-expanded={all}
          className={cn(row, "label text-left text-muted-foreground")}
          onClick={() => setAll(!all)}
        >
          {/* It stands below the names, not below the portraits. */}
          <span className="pl-8.5">{all ? m.nav_fewer() : m.nav_more({ count: others })}</span>
        </button>
      )}
    </>
  )
}

/** The way to the archived rooms, and whether there is something to see to in one. */
function ToArchived() {
  const { waiting, unread = 0, working } = useArchivedStanding() ?? {}
  const { roomId } = useParams({ strict: false })
  const rooms = useRooms()
  const inOne = !!roomId && !rooms?.some((r) => r.id === roomId)
  const [mark, says] = waiting
    ? ["bg-waiting", m.nav_waiting()]
    : unread > 0
      ? ["bg-primary", m.nav_unread({ count: unread })]
      : working
        ? ["bg-working animate-pulse motion-reduce:animate-none", m.nav_working()]
        : []
  const label = [m.room_archived(), says].filter(Boolean).join(", ")
  return (
    <Tooltip>
      <TooltipTrigger
        render={
          <Link
            to="/rooms/archived"
            // From one of them it leads back to the page as that was left.
            search={inOne ? wasLeft().search : {}}
            aria-label={label}
            className={tool}
            onClick={() => inOne || leave()}
          />
        }
      >
        <Archive />
        {mark && (
          <span
            className={cn("absolute top-1/2 left-1/2 mt-[-11px] ml-1 size-2 rounded-full", mark)}
          />
        )}
      </TooltipTrigger>
      <TooltipContent>{m.room_archived()}</TooltipContent>
    </Tooltip>
  )
}

/** The rooms of one directory. Folded, its title tells how it stands with them. */
function Group({
  of: { key, name, path, spaceId, rooms },
  opens,
  children,
}: {
  of: Directory
  /** Whether the user can open a room there. */
  opens: boolean
  children: ReactNode
}) {
  const { roomId } = useParams({ strict: false })
  const [open, fold] = useFold(
    key,
    rooms.some((r) => r.id === roomId),
    roomId,
  )
  const title = useId()
  const asked = useAskedIn()
  const all = rooms.map((room) => standing(room, asked))
  // The next one is likely for the coding agent of the last. One may have left since.
  const last = rooms.map((r) => r.codingAgent ?? r.formerCodingAgents.at(-1)).find(Boolean)
  return (
    <section aria-labelledby={title} className={list}>
      <div className={heading}>
        <h2 className="h-full min-w-0 flex-1">
          <button
            type="button"
            aria-expanded={open}
            title={path}
            className="label flex size-full items-center gap-1 pr-2 pl-1 text-left outline-none hover:bg-foreground/5 focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset"
            onClick={() => fold(open)}
          >
            <ChevronRight className={cn("size-3.5 shrink-0", open && "rotate-90")} />
            <span id={title} className="min-w-0 flex-1 truncate">
              {name}
            </span>
            {!open && (
              <State
                waiting={all.some((s) => s.waiting)}
                asks={all.some((s) => s.asks)}
                working={all.some((s) => s.working)}
                stuck={all.some((s) => s.stuck)}
                unread={all.reduce((sum, s) => sum + s.unread, 0)}
              />
            )}
          </button>
        </h2>
        {opens && (
          <Link
            to="/rooms/new"
            search={{ space: spaceId, directory: path, coding: last && nameOf(last.vendor) }}
            aria-label={m.nav_new_room_in({ place: name })}
            className={tool}
          >
            <Plus />
          </Link>
        )}
      </div>
      {open && children}
    </section>
  )
}

/** A room of the list. */
function RoomRow({ room, agents }: { room: Room; agents: Agent[] }) {
  const portrait = <Faces of={faces(room, agents)} />
  const asked = useAskedIn()
  return (
    <ActionRow room={room} portrait={portrait} className={row}>
      {(topic) => (
        <Link to="/rooms/$roomId" params={{ roomId: room.id }} className={row}>
          {portrait}
          <span className="min-w-0 flex-1 truncate">{topic}</span>
          <State {...standing(room, asked)} className="room-used:sr-only" />
          <span aria-hidden className="hidden w-10 shrink-0 room-used:block" />
        </Link>
      )}
    </ActionRow>
  )
}
