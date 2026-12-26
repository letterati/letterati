import { ContextMenu } from "@base-ui/react/context-menu"
import { useMutation } from "@tanstack/react-query"
import { Link, useParams } from "@tanstack/react-router"
import { cn } from "cn"
import {
  Archive,
  CheckCheck,
  ChevronRight,
  Ellipsis,
  Pencil,
  Pin,
  PinOff,
  Plus,
} from "lucide-react"
import { type ReactNode, useId, useRef, useState } from "react"

import { useArchive } from "@/archive"
import { isHere, useAgents } from "@/lib/agents"
import { nameOf, offered } from "@/lib/coding"
import { useFold } from "@/lib/folds"
import { type Directory, listed } from "@/lib/room-list"
import { api, longestTopic, useArchivedStanding, useRooms } from "@/lib/rooms"
import { useSpaces } from "@/lib/spaces"
import { readAll } from "@/lib/talk"
import { m } from "@/paraglide/messages"
import { Faces, faces } from "@/room"
import { New, row, State } from "@/side-row"
import type { Agent } from "@rpc/letterati/v1/agents_pb"
import type { Room } from "@rpc/letterati/v1/rooms_pb"
import { Button, buttonVariants } from "@/ui/button"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/ui/dropdown-menu"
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
        {loose.map(draw)}
        <Link to="/rooms/new" className={row}>
          <New />
          <span className="truncate">{m.nav_new_room()}</span>
        </Link>
      </section>
      {directories.map((one) => (
        <Group key={one.key} of={one} opens={open.some((s) => s.id === one.spaceId)}>
          {one.rooms.map(draw)}
        </Group>
      ))}
    </>
  )
}

/** The way to the archived rooms, and whether there is something to see to in one. */
function ToArchived() {
  const { waiting, unread = 0, working } = useArchivedStanding() ?? {}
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
      <TooltipTrigger render={<Link to="/rooms/archived" aria-label={label} className={tool} />}>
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
  const all = rooms.map(standing)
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

/** How it stands with a room, for the list. */
function standing({ members, codingAgent: coding, underWay, unread }: Room) {
  return {
    working: members.some((p) => p.workingSince) || !!(underWay?.turns || underWay?.subagents),
    waiting: !!coding?.requests.length,
    background: underWay?.backgroundCommands,
    stuck: members.some((p) => p.problem) || !!coding?.problem,
    unread,
  }
}

/** A room, and what can be done with it from here: in a menu where the pointer is or
 * after a long press, and with a mouse or the keyboard also at the end of the row, in the
 * place of how it stands with the room. */
function RoomRow({ room, agents }: { room: Room; agents: Agent[] }) {
  const { id: roomId, topic, pinned, unread } = room
  const [renaming, setRenaming] = useState(false)
  const [pressed, setPressed] = useState(false)
  const field = useRef<HTMLInputElement>(null)
  /** Whether the keyboard is to go on from the row, once that is there again. */
  const back = useRef(false)
  const act = useMutation({ mutationFn: (what: () => Promise<unknown>) => what() })
  const rename = useMutation({ mutationFn: (to: string) => api.rename({ roomId, topic: to }) })
  const { archive, dialog, failed } = useArchive(room)
  const shown = rename.isPending ? rename.variables : topic
  const portrait = <Faces of={faces(room, agents)} />

  function renamed(to: string | undefined, byKey: boolean) {
    back.current = byKey
    setRenaming(false)
    const next = to?.trim().replaceAll(/\s+/g, " ")
    if (next && next !== topic) rename.mutate(next)
  }

  const menu = (
    <DropdownMenuContent
      className="w-auto min-w-40"
      // The field is there already when the menu closes.
      finalFocus={() => field.current ?? true}
    >
      <DropdownMenuItem
        onClick={() => act.mutate(() => api.setPinned({ roomId, pinned: !pinned }))}
      >
        {pinned ? <PinOff /> : <Pin />}
        {pinned ? m.room_unpin() : m.room_pin()}
      </DropdownMenuItem>
      <DropdownMenuItem onClick={() => setRenaming(true)}>
        <Pencil />
        {m.room_rename()}
      </DropdownMenuItem>
      {unread > 0 && (
        <DropdownMenuItem onClick={() => act.mutate(() => readAll(room))}>
          <CheckCheck />
          {m.room_mark_read()}
        </DropdownMenuItem>
      )}
      <DropdownMenuSeparator />
      <DropdownMenuItem onClick={archive}>
        <Archive />
        {m.room_archive()}
      </DropdownMenuItem>
    </DropdownMenuContent>
  )

  return (
    <div>
      <div className="group/room relative">
        <ContextMenu.Root open={pressed} onOpenChange={setPressed} disabled={renaming}>
          <ContextMenu.Trigger>
            {renaming ? (
              <Topic of={topic} portrait={portrait} field={field} done={renamed} />
            ) : (
              <Link
                ref={(link: HTMLAnchorElement | null) => {
                  if (!link || !back.current) return
                  back.current = false
                  link.focus()
                }}
                to="/rooms/$roomId"
                params={{ roomId }}
                className={row}
                // Lifting the finger after a long press is no press on the row.
                onClick={(e) => pressed && e.preventDefault()}
              >
                {portrait}
                <span className="min-w-0 flex-1 truncate">{shown}</span>
                <State {...standing(room)} className="room-used:sr-only" />
                <span aria-hidden className="hidden w-10 shrink-0 room-used:block" />
              </Link>
            )}
          </ContextMenu.Trigger>
          {menu}
        </ContextMenu.Root>
        {/* It stays while one renames the room: the menu closes at it. */}
        <div
          className={cn(
            "absolute inset-y-0 right-1 flex items-center opacity-0 room-used:opacity-100 [@media(hover:none)]:hidden",
            renaming && "invisible",
          )}
        >
          <Button
            variant="ghost"
            size="icon-xs"
            aria-label={m.room_archive_name({ topic })}
            title={m.room_archive()}
            className={small}
            onClick={archive}
          >
            <Archive />
          </Button>
          <DropdownMenu>
            <DropdownMenuTrigger
              render={
                <Button
                  variant="ghost"
                  size="icon-xs"
                  aria-label={m.room_more({ topic })}
                  className={small}
                />
              }
            >
              <Ellipsis />
            </DropdownMenuTrigger>
            {menu}
          </DropdownMenu>
        </div>
      </div>
      {(act.error || rename.error || failed) && (
        <p role="alert" className="caption px-2 py-1 text-pretty text-stuck">
          {m.models_failed()}
        </p>
      )}
      {dialog}
    </div>
  )
}

const small = "text-muted-foreground hover:text-foreground [&_svg]:size-4!"

/** What a room is about, to be changed in the place of its row. It is done once: closing
 * it takes the focus from it as well. */
function Topic({
  of: topic,
  portrait,
  field,
  done,
}: {
  of: string
  portrait: ReactNode
  field: React.RefObject<HTMLInputElement | null>
  /** Without words nothing is to change. */
  done(to: string | undefined, byKey: boolean): void
}) {
  const over = useRef(false)
  function finish(to: string | undefined, byKey: boolean) {
    if (over.current) return
    over.current = true
    done(to, byKey)
  }
  return (
    <div className={cn(row, "bg-sidebar-accent ring-2 ring-ring ring-inset")}>
      {portrait}
      <input
        ref={field}
        defaultValue={topic}
        maxLength={longestTopic}
        aria-label={m.room_topic()}
        autoComplete="off"
        spellCheck={false}
        className="min-w-0 flex-1 bg-transparent outline-none max-md:text-base"
        onFocus={(e) => e.currentTarget.select()}
        onBlur={(e) => finish(e.currentTarget.value, false)}
        onKeyDown={(e) => {
          if (e.nativeEvent.isComposing) return
          if (e.key === "Enter") finish(e.currentTarget.value, true)
          else if (e.key === "Escape") finish(undefined, true)
        }}
      />
    </div>
  )
}
