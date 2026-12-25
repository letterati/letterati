import { Logo, Seal } from "@letterati/react"
import { Link } from "@tanstack/react-router"
import { cn } from "cn"
import { Archive, ChevronRight, Monitor, Moon, Plus, Settings, Sun } from "lucide-react"
import { type ReactNode, useState } from "react"

import type { Agent } from "@rpc/letterati/v1/agents_pb"
import type { Room } from "@rpc/letterati/v1/rooms_pb"

import { isHere, standingOf, useAgents } from "@/lib/agents"
import { useCore } from "@/lib/core"
import { useNext } from "@/lib/draft"
import { type Theme, theme, themes } from "@/lib/look"
import { useRooms } from "@/lib/rooms"
import { useSpaces } from "@/lib/spaces"
import { m } from "@/paraglide/messages"
import { Away } from "@/pausing"
import { Faces, faces } from "@/room"
import { Button, buttonVariants } from "@/ui/button"
import { Tooltip, TooltipContent, TooltipTrigger } from "@/ui/tooltip"

const icons = { system: Monitor, day: Sun, night: Moon }
export const themeNames: Record<Theme, () => string> = {
  system: m.theme_system,
  day: m.theme_day,
  night: m.theme_night,
}

function ThemeButton() {
  const now = theme.use()
  const Icon = icons[now]
  const label = `${m.settings_appearance()}: ${themeNames[now]()}`
  return (
    <Tooltip>
      <TooltipTrigger
        render={
          <Button
            variant="ghost"
            size="icon"
            aria-label={label}
            className="text-muted-foreground hover:text-foreground max-md:size-11"
            onClick={() => theme.set(themes[(themes.indexOf(now) + 1) % themes.length]!)}
          />
        }
      >
        <Icon />
      </TooltipTrigger>
      <TooltipContent>{label}</TooltipContent>
    </Tooltip>
  )
}

/** A row of a side. */
export const row =
  "ui relative flex h-8.5 min-w-0 items-center gap-2.5 px-2 outline-none hover:bg-foreground/5 focus-visible:ring-2 focus-visible:ring-ring aria-[current=page]:bg-sidebar-accent max-md:h-11.5 pointer-coarse:h-11.5"

function Agents() {
  const agents = useAgents()
  const next = useNext()
  if (!agents) return null
  const parted = agents.filter((a) => standingOf(a) === "parted")
  const here = agents.filter((a) => !parted.includes(a))
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-px">
      {here.map((agent) => (
        <Row key={agent.id} agent={agent} />
      ))}
      <Link to="/agents/$agentId" params={{ agentId: next }} className={row}>
        <New />
        <span className="truncate">{m.nav_new_agent()}</span>
      </Link>
      {parted.length > 0 && <Parted agents={parted} alone={here.length === 0} />}
    </div>
  )
}

/** Those the user has said goodbye to, folded away unless there is nobody
 * else. */
function Parted({ agents, alone }: { agents: Agent[]; alone: boolean }) {
  const [chosen, choose] = useState<boolean>()
  const shown = chosen ?? alone
  return (
    <>
      <button
        type="button"
        aria-expanded={shown}
        onClick={() => choose(!shown)}
        className={cn(row, "text-left text-muted-foreground")}
      >
        <span className="grid size-6 shrink-0 place-items-center">
          <ChevronRight className={cn("size-4", shown && "rotate-90")} />
        </span>
        <span className="truncate">{m.agent_parted()}</span>
        <span className="caption min-w-0 flex-1 tabular-nums">{agents.length}</span>
        {!shown && (
          <State working={false} stuck={false} unread={agents.reduce((n, a) => n + a.unread, 0)} />
        )}
      </button>
      {shown && agents.map((agent) => <Row key={agent.id} agent={agent} />)}
    </>
  )
}

const New = () => (
  <span className="grid size-6 shrink-0 place-items-center rounded-full border border-dashed border-input text-muted-foreground">
    <Plus className="size-4.25" />
  </span>
)

/** Nobody can be brought into a room before one has answered, but a coding
 * agent needs no more than a machine to work on. */
function Rooms() {
  const rooms = useRooms()
  const agents = useAgents()
  const spaces = useSpaces().data?.spaces
  if (!rooms || !agents) return null
  if (!rooms.length && !spaces?.length && !agents.some(isHere)) return null
  return (
    <section aria-label={m.nav_rooms()} className="mt-4 grid grid-cols-[minmax(0,1fr)] gap-px">
      <div className="flex h-8 items-center justify-between pl-2 text-muted-foreground max-md:h-11">
        <h2 className="label">{m.nav_rooms()}</h2>
        <Tooltip>
          <TooltipTrigger
            render={
              <Link
                to="/rooms/archived"
                aria-label={m.room_archived()}
                className={cn(
                  buttonVariants({ variant: "ghost", size: "icon-sm" }),
                  "text-muted-foreground hover:text-foreground max-md:size-11 pointer-coarse:size-11",
                )}
              />
            }
          >
            <Archive />
          </TooltipTrigger>
          <TooltipContent>{m.room_archived()}</TooltipContent>
        </Tooltip>
      </div>
      {rooms.map((room) => (
        <RoomRow key={room.id} room={room} agents={agents} />
      ))}
      <Link to="/rooms/new" className={row}>
        <New />
        <span className="truncate">{m.nav_new_room()}</span>
      </Link>
    </section>
  )
}

function RoomRow({ room, agents }: { room: Room; agents: Agent[] }) {
  const { members, codingAgent: coding } = room
  return (
    <Link to="/rooms/$roomId" params={{ roomId: room.id }} className={row}>
      <Faces of={faces(room, agents)} />
      <span className="min-w-0 flex-1 truncate">{room.topic}</span>
      <State
        working={members.some((p) => p.workingSince) || !!coding?.turn}
        waiting={!!coding?.requests.length}
        stuck={members.some((p) => p.problem) || !!coding?.problem}
        unread={room.unread}
      />
    </Link>
  )
}

function Row({ agent }: { agent: Agent }) {
  const state = standingOf(agent)
  return (
    <Link to="/agents/$agentId" params={{ agentId: agent.id }} className={row}>
      <Seal name={agent.name} hue={agent.hue} size={24} />
      <span className="min-w-0 flex-1 truncate">{agent.name}</span>
      {/* The fold says it of those who are in it. */}
      {state !== "parted" && <Away agent={agent} />}
      <State
        working={state === "here" && !!agent.workingSince}
        stuck={!!agent.problem}
        unread={agent.unread}
      />
    </Link>
  )
}

function State({
  working,
  waiting = false,
  stuck,
  unread,
}: {
  working: boolean
  /** For the user to decide something. */
  waiting?: boolean
  stuck: boolean
  unread: number
}) {
  return (
    <>
      {waiting ? (
        <span className="caption shrink-0 bg-waiting px-1.5 py-0.5 text-on-waiting">
          {m.nav_waiting()}
        </span>
      ) : working ? (
        <span className="mr-1 size-2 shrink-0 rounded-full bg-working">
          <span className="sr-only">{m.nav_working()}</span>
        </span>
      ) : (
        stuck && <span className="caption shrink-0 text-stuck">{m.nav_stuck()}</span>
      )}
      {unread > 0 && (
        <span className="caption min-w-4.5 shrink-0 rounded-full bg-primary px-1 py-px text-center font-semibold text-primary-foreground tabular-nums">
          <span aria-hidden>{unread}</span>
          <span className="sr-only">{m.nav_unread({ count: unread })}</span>
        </span>
      )}
    </>
  )
}

export const Side = () => (
  <SideOf
    label={m.nav_label()}
    footer={
      <Link to="/settings" className={cn(row, "flex-1")}>
        <Settings className="size-4.25 text-muted-foreground" />
        <span className="truncate">{m.nav_settings()}</span>
      </Link>
    }
  >
    <Agents />
    <Rooms />
  </SideOf>
)

/** What stands beside the pages: the way to each of them. */
export function SideOf({
  label,
  footer,
  children,
}: {
  label: string
  /** The way elsewhere. */
  footer: ReactNode
  children: ReactNode
}) {
  const core = useCore()
  return (
    <nav
      aria-label={label}
      className="flex h-full min-h-0 flex-col bg-sidebar text-sidebar-foreground"
    >
      <div className="px-4.5 pt-4.5 pb-3.5">
        <Link
          to="/"
          className="inline-flex outline-none focus-visible:ring-2 focus-visible:ring-ring"
        >
          <Logo kind="lockup" height={26} dot={false} />
        </Link>
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto px-2.5">{children}</div>
      {core.state === "lost" && (
        <output className="label px-4.5 py-2 text-stuck">{m.core_lost()}</output>
      )}
      <div className="flex items-center gap-1 border-t px-2.5 py-2">
        {footer}
        <ThemeButton />
      </div>
    </nav>
  )
}
