import { timestampMs } from "@bufbuild/protobuf/wkt"
import { Seal } from "@letterati/react"
import { cn } from "cn"
import { CircleStop, MessageCircle } from "lucide-react"
import { type ReactNode, useState } from "react"

import type { Agent } from "@rpc/letterati/v1/agents_pb"
import type { Room, RoomMember } from "@rpc/letterati/v1/rooms_pb"

import { Composer } from "@/composer"
import { Conversation, Replaced, Trouble } from "@/conversation"
import { Until } from "@/elapsed"
import { personOf } from "@/lib/coding"
import type { Person } from "@/lib/mention"
import { api, speakTo } from "@/lib/rooms"
import { nudge, say } from "@/lib/talk"
import { m } from "@/paraglide/messages"
import { Present } from "@/present"
import { RoomDialog } from "@/room-dialog"
import { Button } from "@/ui/button"

/** The agents of a room: who they are, and what there is to say of them. */
export function useMembers(room: Room, agents: Agent[], archived: boolean) {
  const { members, nextAt, codingAgent } = room
  const next = nextAt && timestampMs(nextAt)
  // Those who left are still named over what they said.
  const who = (of: string): Person => agents.find((a) => a.id === of) ?? { id: of, name: "" }
  const working = members.find((p) => p.workingSince)
  // The light goes out where it was.
  const [last, setLast] = useState(working?.agentId)
  if (working && working.agentId !== last) setLast(working.agentId)
  const present = working ? who(working.agentId) : last === undefined ? undefined : who(last)
  const stuck = members.flatMap(({ agentId, problem, workingSince }) =>
    problem && !workingSince ? [{ id: agentId, name: who(agentId).name, problem }] : [],
  )
  const replaced = members.flatMap(({ agentId, problem, standIn }) =>
    standIn && !problem && !archived && !agents.find((a) => a.id === agentId)?.dormantSince
      ? [{ id: agentId, name: who(agentId).name, standIn }]
      : [],
  )
  const away = agents.filter((a) => a.dormantSince && members.some((p) => p.agentId === a.id))
  let status: ReactNode = null
  if (archived) status = m.room_is_archived()
  else if (!codingAgent && away.length > 0 && away.length === members.length)
    status = away.some((a) => a.goodbyeAt) ? m.room_all_parted() : m.room_all_paused()
  // One that is stuck tries again by itself, which is told elsewhere.
  else if (next && members.length > 0 && stuck.length === 0)
    status = (
      <Until key={next} at={next}>
        {/* A coding agent never pauses, so there it is about the agent alone. */}
        {codingAgent
          ? m.coding_agent_rests({ name: who(members[0]!.agentId).name })
          : m.room_rests()}
      </Until>
    )
  return { who, present, working, next, stuck, replaced, status }
}

/** What an agent does just now. */
export const doingOf = (
  { name }: Person,
  { workingIn, searching }: Pick<RoomMember, "workingIn" | "searching">,
) =>
  workingIn
    ? m.chat_working_in({ name, space: workingIn })
    : searching
      ? m.chat_searching({ name })
      : m.chat_writing({ name })

/** The conversation with several agents, of whom one speaks at a time. */
export function RoomTalk({
  room,
  archived,
  agents,
}: {
  room: Room
  archived: boolean
  agents: Agent[]
}) {
  const { id, topic, members } = room
  const { who, present, working, next, stuck, replaced, status } = useMembers(
    room,
    agents,
    archived,
  )
  const people = members.map(({ agentId }) => here(who(agentId)))
  const several = people.length > 1
  const speaksTo = people.find((p) => p.id === room.recipient) ?? people[0]
  const nudging = nudges(room, archived, people)

  return (
    <Conversation
      id={id}
      name={topic}
      unread={room.unread}
      who={who}
      present={present}
      since={working?.workingSince}
      place={working?.workingIn}
      searching={working?.searching}
      room
      nudge={nudging}
      head={
        <>
          <h1 className="ui-strong min-w-0 flex-1 truncate">{topic}</h1>
          {(working || next) && <Stop id={id} />}
          <Present room={room} people={people} nudge={nudging} />
          <RoomDialog room={room} archived={archived} people={people} agents={agents} />
        </>
      }
      status={status}
      trouble={
        <>
          <Trouble of={stuck} />
          <Replaced of={replaced} />
        </>
      }
    >
      <Composer
        draft={`rooms/${id}`}
        near={[id]}
        name={speaksTo?.name ?? m.room_everyone()}
        hue={working && present?.hue}
        working={!!working}
        people={people}
        recipient={speaksTo?.id}
        speakTo={(one) => speakTo(id, one)}
        nudge={archived ? undefined : (one) => nudge(id, one)}
        placeholder={
          working && !several
            ? m.chat_say_more()
            : speaksTo
              ? m.chat_say({ name: speaksTo.name })
              : m.room_say()
        }
        send={(text, to, files, all) => say(id, text, to, files, all)}
      />
    </Conversation>
  )
}

/** Whatever goes on ends at once, and nothing is lost by it. */
export function Stop({ id }: { id: string }) {
  const [failed, setFailed] = useState(false)
  return (
    <>
      {failed && (
        <span role="alert" className="label text-stuck max-md:sr-only">
          {m.models_failed()}
        </span>
      )}
      <Button
        variant="outline"
        className="max-md:h-11"
        onClick={() => {
          setFailed(false)
          api.stop({ roomId: id }).catch(() => setFailed(true))
        }}
      >
        <CircleStop />
        {m.room_stop()}
      </Button>
    </>
  )
}

/** An agent as one of those the user can speak to. */
const here = (agent: Person & Partial<Pick<Agent, "dormantSince">>): Person => ({
  ...agent,
  away: !!agent.dormantSince,
})

/** Everybody in a room but the user. */
export const faces = ({ members, codingAgent }: Room, agents: Agent[]): Person[] => [
  ...agents.filter((a) => members.some((p) => p.agentId === a.id)).map(here),
  ...(codingAgent ? [{ ...personOf(codingAgent), away: !codingAgent.spaceId }] : []),
]

/** Nudges one by its portrait, where several are there and somebody can be. */
export function nudges({ id }: Room, archived: boolean, people: Person[]) {
  if (archived || people.length < 2) return undefined
  const near = people.filter((p) => !p.away).map((p) => p.id)
  return { near, nudge: (one: string) => nudge(id, one) }
}

/** Those who are there, one over the other, as a portrait of the room. */
export function Faces({ of, className }: { of: Person[]; className?: string }) {
  const [one, two] = of
  if (!one)
    return <MessageCircle className={cn("size-6 p-0.75 text-muted-foreground", className)} />
  if (!two) return <Seal {...one} size={24} className={className} />
  return (
    <span className={cn("relative block size-6 shrink-0", className)}>
      <Seal {...one} size={17} className="absolute! top-0 left-0" />
      <Seal {...two} size={17} className="absolute! right-0 bottom-0" />
    </span>
  )
}
