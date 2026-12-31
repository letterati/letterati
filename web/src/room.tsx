import { timestampMs } from "@bufbuild/protobuf/wkt"
import { Seal } from "@letterati/react"
import { cn } from "cn"
import { MessageCircle } from "lucide-react"
import { type ReactNode, useState } from "react"

import type { Agent } from "@rpc/letterati/v1/agents_pb"
import type { Room, RoomMember } from "@rpc/letterati/v1/rooms_pb"

import { Aside, Beside, PaneButton, usePane } from "@/aside"
import { Shelved } from "@/archive"
import { Composer } from "@/composer"
import { Conversation, Trouble } from "@/conversation"
import { Doing } from "@/doing"
import { useLeft } from "@/elapsed"
import { useComers } from "@/joining"
import { wasLeft } from "@/lib/archived"
import { personOf } from "@/lib/coding"
import type { Person } from "@/lib/mention"
import { portraitOf } from "@/lib/portrait"
import { speakTo } from "@/lib/rooms"
import { nudge, say } from "@/lib/talk"
import { m } from "@/paraglide/messages"
import { Present } from "@/present"

/** An archived room belongs to the page of those, which is there as it was left. The side
 * leads to all others. */
export const backOf = (archived: boolean) =>
  archived ? ({ to: "/rooms/archived", search: wasLeft().search } as const) : undefined

/** Who of some agents is at work, the first to begin first, and whose light there is: theirs,
 * or that of whoever was last, since it goes out where it was. */
export function useWorking(members: RoomMember[], who: (id: string) => Person) {
  const working = members
    .flatMap((one) => (one.workingSince ? { ...one, workingSince: one.workingSince } : []))
    .toSorted((a, b) => timestampMs(a.workingSince) - timestampMs(b.workingSince))
  const now = working.map((p) => p.agentId)
  const [last, setLast] = useState(now)
  if (now.length > 0 && now.join() !== last.join()) setLast(now)
  return { working, present: (now.length > 0 ? now : last).map(who) }
}

/** The agents of a room: who they are, and what there is to say of them. */
export function useMembers(room: Room, agents: Agent[], archived: boolean) {
  const { members, nextAt, codingAgent } = room
  const next = nextAt && timestampMs(nextAt)
  // Those who left are still named over what they said.
  const who = (of: string): Person => agents.find((a) => a.id === of) ?? { id: of, name: "" }
  const { working, present } = useWorking(members, who)
  const stuck = members.flatMap(({ agentId, problem, workingSince }) =>
    problem && !workingSince ? [{ id: agentId, name: who(agentId).name, problem }] : [],
  )
  const away = agents.filter((a) => a.dormantSince && members.some((p) => p.agentId === a.id))
  let status: ReactNode = null
  if (archived) status = <Shelved room={room.id} />
  else if (!codingAgent && away.length > 0 && away.length === members.length)
    status = away.some((a) => a.goodbyeAt) ? m.room_all_parted() : m.room_all_paused()
  // A coding agent never pauses, so there it is about the agent alone.
  const rests =
    next && members.length > 0
      ? {
          until: next,
          text: codingAgent
            ? m.coding_agent_rests({ name: who(members[0]!.agentId).name })
            : m.room_rests(),
        }
      : undefined
  return { who, present, working, rests, stuck, status }
}

/** That they go on by themselves after a while, and when. */
export function Rests({
  room,
  of: { until, text },
}: {
  room: string
  of: { until: number; text: string }
}) {
  const seconds = useLeft(until)
  if (seconds <= 5) return null
  return (
    <Doing room={room} left={seconds}>
      {text}
    </Doing>
  )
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

/** What is done where several can be at work, and since when. */
export function AllDoing({
  room,
  working,
  who,
}: {
  room: string
  /** At least one, the first to begin first. */
  working: RoomMember[]
  who(id: string): Person
}) {
  const [first] = working
  return (
    <Doing room={room} since={first!.workingSince}>
      {working.length > 1
        ? m.room_at_work({
            names: working.map((p) => who(p.agentId).name).join(m.list_separator()),
          })
        : doingOf(who(first!.agentId), first!)}
    </Doing>
  )
}

/** The conversation with several agents. */
export function RoomTalk({
  room,
  archived,
  agents,
}: {
  room: Room
  archived: boolean
  agents: Agent[]
}) {
  const { id, topic } = room
  const { who, present, working, rests, stuck, status } = useMembers(room, agents, archived)
  const people = faces(room, agents)
  const several = people.length > 1
  const speaksTo = people.find((p) => p.id === room.recipient) ?? people[0]
  const nudging = nudges(room, archived, people)
  const pane = usePane(id)
  const comers = useComers(room, `rooms/${id}`, people, agents)

  return (
    <Beside
      pane={pane}
      aside={<Aside room={room} archived={archived} people={people} agents={agents} pane={pane} />}
    >
      <Conversation
        id={id}
        name={topic}
        back={backOf(archived)}
        unread={room.unread}
        draft={`rooms/${id}`}
        who={who}
        present={present}
        since={working[0]?.workingSince}
        room
        pair={people.length === 1}
        told
        nudge={nudging}
        head={
          <>
            <h1 className="ui-strong min-w-0 flex-1 truncate">{topic}</h1>
            <Present room={room} people={people} nudge={nudging} />
            <PaneButton pane={pane} />
          </>
        }
        status={status}
        trouble={<Trouble of={stuck} />}
      >
        <Composer
          draft={`rooms/${id}`}
          comers={comers}
          called={who}
          near={[id]}
          name={speaksTo?.name ?? m.room_everyone()}
          hue={working.length === 1 ? present[0]!.hue : undefined}
          working={working.length > 0}
          people={people}
          recipient={speaksTo?.id}
          speakTo={(one) => speakTo(id, one)}
          nudge={archived ? undefined : (one) => nudge(id, one)}
          placeholder={
            working.length > 0 && !several
              ? m.chat_say_more()
              : speaksTo
                ? m.chat_say({ name: speaksTo.name })
                : m.room_say_nobody()
          }
          above={
            working.length > 0 ? (
              <AllDoing room={id} working={working} who={who} />
            ) : (
              rests && <Rests key={rests.until} room={id} of={rests} />
            )
          }
          send={(...what) => say(id, ...what)}
        />
      </Conversation>
    </Beside>
  )
}

/** An agent as one of those the user can speak to. */
export const here = (agent: Person & Partial<Pick<Agent, "dormantSince">>): Person => ({
  ...agent,
  away: !!agent.dormantSince,
})

/** Everybody in a room but the user, the agents in the order they have everywhere. */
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
  if (!two) return <Seal {...portraitOf(one)} size={24} className={className} />
  return (
    <span className={cn("relative block size-6 shrink-0", className)}>
      <Seal {...portraitOf(one)} size={17} className="absolute! top-0 left-0" />
      <Seal {...portraitOf(two)} size={17} className="absolute! right-0 bottom-0" />
    </span>
  )
}
