import { timestampMs } from "@bufbuild/protobuf/wkt"
import { Link } from "@tanstack/react-router"
import { cn } from "cn"
import { useMemo } from "react"

import { Aside, Beside, PaneButton, usePane } from "@/aside"
import { Asks } from "@/coding-asks"
import { Steps } from "@/coding-steps"
import { Composer } from "@/composer"
import { Conversation, Replaced, Trouble as Stuck, type Work } from "@/conversation"
import { Doing } from "@/doing"
import { personOf, trouble, useStanding } from "@/lib/coding"
import type { Person } from "@/lib/mention"
import { plain } from "@/lib/plain"
import { speakTo } from "@/lib/rooms"
import { useSpaces } from "@/lib/spaces"
import { words } from "@/lib/steps"
import { nudge, say, saidAt } from "@/lib/talk"
import { useTurns } from "@/lib/turns"
import { Note } from "@/note"
import { m } from "@/paraglide/messages"
import { Present } from "@/present"
import { doingOf, faces, nudges, Rests, useMembers } from "@/room"
import { type Room as Place, Sentence, Turn } from "@/turn"
import type { Agent } from "@rpc/letterati/v1/agents_pb"
import {
  type CodingAgent,
  type CodingProblem,
  CodingProblem_Kind as Problem,
  CodingStep_Kind as Kind,
  type CodingTurn,
} from "@rpc/letterati/v1/coding_agents_pb"
import type { Room, RoomMember } from "@rpc/letterati/v1/rooms_pb"
import { buttonVariants } from "@/ui/button"

/** A room with a coding agent, where one sees what it does. An agent may be
 * there too, who is shown as in any other room. */
export function CodingRoom({
  room,
  coding,
  agents,
  archived,
}: {
  room: Room
  coding: CodingAgent
  agents: Agent[]
  archived: boolean
}) {
  const { id, topic } = room
  const { turn, requests, spaceId, spaceName, directory, problem, away, revision } = coding
  const who = personOf(coding)
  const people = faces(room, agents)
  const several = people.length > 1
  const { who: agent, ...rest } = useMembers(room, agents, archived)
  const { present, working, rests, stuck, replaced, status } = rest
  const anybody = (of: string) => (of === coding.id ? who : agent(of))
  const speaksTo = people.find((p) => p.id === room.recipient) ?? who
  const nudging = nudges(room, archived, people)
  const turns = useTurns(id)
  const latest = turns?.turns.at(-1)?.id
  const place = useMemo<Place>(
    () => ({ directory, said: (event) => saidAt(id, event) }),
    [id, directory],
  )
  const [request] = requests
  const busy = !!turn && !request && !away
  const pane = usePane(id)
  const facts = { name: who.name, space: spaceName, directory }

  const draw: Work["draw"] = (of, live, to, face) => (
    <Turn
      face={face}
      turn={of}
      who={who}
      named={several || !!to?.length}
      to={to}
      revision={revision}
      room={place}
      live={live}
      onFiles={() => pane.open("changes")}
      trouble={
        of.problem &&
        // While it lasts, it is told at the box one writes in.
        (of.id !== latest || !problem) && (
          <Trouble
            {...facts}
            room={id}
            problem={of.problem}
            coding={coding}
            // What there is to do about an older one is long done.
            over={of.id !== latest}
          />
        )
      }
    />
  )

  return (
    <Beside
      pane={pane}
      aside={
        <Aside
          room={room}
          archived={archived}
          people={people}
          agents={agents}
          pane={pane}
          turns={turns}
        />
      }
    >
      <Conversation
        id={id}
        name={topic}
        unread={room.unread}
        who={anybody}
        present={present}
        since={working?.workingSince}
        place={working?.workingIn}
        searching={working?.searching}
        room={several}
        told
        nudge={nudging}
        // Where it waits for somebody else, it is not at work.
        work={{ turns, draw, by: who, busy }}
        head={
          <>
            <h1 className="ui-strong min-w-0 flex-1 truncate">{topic}</h1>
            <Present room={room} people={people} nudge={nudging} />
            <PaneButton pane={pane} />
          </>
        }
        status={several ? status : archived && m.room_is_archived()}
        trouble={
          <>
            <Stuck of={stuck} />
            <Replaced of={replaced} />
            {request && (
              <Asks
                key={request.id}
                who={who}
                request={request}
                more={requests.length - 1}
                place={place}
              />
            )}
            {away ? (
              <Note text={m.coding_away(facts)}>
                <SpaceLink id={spaceId} />
              </Note>
            ) : (
              problem && (
                <div className="mb-3">
                  <Trouble {...facts} room={id} problem={problem} coding={coding} />
                </div>
              )
            )}
          </>
        }
      >
        {!spaceId && (
          <Note text={m.coding_space_gone({ space: spaceName })}>
            <Link
              to="/rooms/new"
              className={cn(buttonVariants({ variant: "outline" }), "max-md:h-11")}
            >
              {m.coding_new_room()}
            </Link>
          </Note>
        )}
        {/* An agent hears the user without it. */}
        {(spaceId || several) && (
          <Composer
            draft={`rooms/${id}`}
            near={[id]}
            name={speaksTo.name}
            hue={several ? (busy ? who : working && present)?.hue : who.hue}
            working={busy || !!working}
            people={several ? people : undefined}
            recipient={speaksTo.id}
            speakTo={(one) => speakTo(id, one)}
            nudge={archived ? undefined : (one) => nudge(id, one)}
            placeholder={turn && !several ? m.chat_say_more() : m.chat_say({ name: speaksTo.name })}
            above={
              turn || working ? (
                <AtWork
                  room={id}
                  coding={turn && { ...coding, turn }}
                  who={who}
                  named={several}
                  member={working}
                  agent={present}
                  place={place}
                />
              ) : (
                rests && <Rests key={rests.until} room={id} of={rests} />
              )
            }
            send={(text, to, files, all, quote) => say(id, text, to, files, all, quote)}
          />
        )}
      </Conversation>
    </Beside>
  )
}

const SpaceLink = ({ id }: { id: string }) => (
  <Link
    to="/admin/spaces/$spaceId"
    params={{ spaceId: id }}
    className={cn(buttonVariants({ variant: "outline" }), "max-md:h-11")}
  >
    {m.coding_open_space()}
  </Link>
)

/** What is done there now, or what keeps it, and since when: by the coding agent,
 * by the agent, or by both. */
function AtWork({
  room,
  coding,
  who,
  named,
  member,
  agent,
  place,
}: {
  room: string
  /** The coding agent, if it has a turn. */
  coding?: CodingAgent & { turn: CodingTurn }
  who: Person
  /** It is not the only one who can be at work. */
  named: boolean
  member?: RoomMember
  agent?: Person
  place: Place
}) {
  if (!coding)
    return (
      member &&
      agent && (
        <Doing room={room} since={member.workingSince}>
          {doingOf(agent, member)}
        </Doing>
      )
    )
  const { requests, stopping, away, turn } = coding
  const [request] = requests
  const waits = !stopping && !!request
  if (member && agent && !stopping && !waits && !away) {
    const both = [agent, who].map((p) => p.name).join(m.list_separator())
    const since = [member.workingSince, turn.startedAt]
      .flatMap((at) => at ?? [])
      .toSorted((a, b) => timestampMs(a) - timestampMs(b))[0]
    return (
      <Doing room={room} since={since}>
        {m.room_at_work({ names: both })}
      </Doing>
    )
  }
  const at = !stopping && !waits && !away ? turn.at : undefined
  const since = waits ? request.askedAt : (at?.startedAt ?? turn.startedAt)
  const heard = at?.kind === Kind.HEARD ? place.said(at.event) : undefined
  return (
    // An agent can still be stopped while the coding agent stops already.
    <Doing room={room} since={away ? undefined : since} stops={stopping && !member}>
      {named && <strong className="ui-strong mr-2">{who.name}</strong>}
      {stopping ? (
        m.coding_stopping()
      ) : waits ? (
        <span className="label bg-waiting px-1.5 py-0.5 text-on-waiting">{m.coding_waits()}</span>
      ) : at ? (
        <Sentence of={words(at, place.directory, heard)} />
      ) : (
        (away ? m.coding_was_working : m.coding_working)()
      )}
    </Doing>
  )
}

/** Why it does not go on, what it or the machine said, and what to do. */
function Trouble({
  room,
  problem,
  coding,
  name,
  space,
  directory,
  over = false,
}: {
  room: string
  problem: CodingProblem
  coding: CodingAgent
  name: string
  space: string
  directory: string
  /** It is only to be read any more. */
  over?: boolean
}) {
  const { kind } = problem
  const { spaceId } = coding
  const toRun = !over && !!spaceId && (kind === Problem.SIGNED_OUT || kind === Problem.MISSING)
  const { standing } = useStanding(room, coding, toRun)
  const on = useSpaces().data?.spaces.find((s) => s.id === spaceId)
  const { text, todo } = trouble(problem, { name, space, directory }, coding)
  // What was found on the machine may be older than what went wrong.
  const steps = toRun && standing && { ...standing, installed: kind !== Problem.MISSING }
  const detail = plain(problem.detail)
  return (
    <div
      className={cn("grid grid-cols-[minmax(0,1fr)] gap-1.5", !over && "bg-stuck/8 px-3.5 py-2.5")}
    >
      <p className={cn("ui wrap-anywhere", over ? "text-muted-foreground" : "text-stuck")}>
        {text} {!over && !steps && <span className="text-foreground">{todo}</span>}
      </p>
      {detail && (
        <p className="caption max-h-32 overflow-y-auto wrap-anywhere whitespace-pre-wrap text-muted-foreground">
          {detail}
        </p>
      )}
      {steps && (
        <Steps standing={steps} space={space} on={on}>
          {m.coding_step_say()}
        </Steps>
      )}
      {!over && (kind === Problem.EXCLUSIVE || kind === Problem.TAKEN) && (
        <div>
          <SpaceLink id={spaceId} />
        </div>
      )}
    </div>
  )
}
