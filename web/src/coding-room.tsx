import { timestampMs } from "@bufbuild/protobuf/wkt"
import { useMutation } from "@tanstack/react-query"
import { Link } from "@tanstack/react-router"
import { cn } from "cn"
import { CircleStop } from "lucide-react"
import { useMemo, useState } from "react"

import { Asks } from "@/coding-asks"
import { SettingsLine } from "@/coding-settings"
import { Steps } from "@/coding-steps"
import { Composer } from "@/composer"
import { Conversation, Replaced, Trouble as Stuck, type Work } from "@/conversation"
import { Elapsed } from "@/elapsed"
import {
  api,
  choices,
  nameOf,
  personOf,
  remembered,
  type Settings,
  trouble,
  useStanding,
} from "@/lib/coding"
import { last, short } from "@/lib/path"
import { plain } from "@/lib/plain"
import { api as rooms, speakTo } from "@/lib/rooms"
import { useSpaces } from "@/lib/spaces"
import { words } from "@/lib/steps"
import { nudge, say, saidAt } from "@/lib/talk"
import { useTurns } from "@/lib/turns"
import { Why } from "@/models"
import { Note } from "@/note"
import { m } from "@/paraglide/messages"
import { faces, nudges, Stop, useMembers } from "@/room"
import { Present } from "@/present"
import { RoomDialog } from "@/room-dialog"
import { type Room as Place, Sentence, Turn } from "@/turn"
import type { Agent } from "@rpc/letterati/v1/agents_pb"
import {
  type CodingAgent,
  type CodingProblem,
  CodingProblem_Kind as Problem,
  CodingStep_Kind as Kind,
  type CodingTurn,
} from "@rpc/letterati/v1/coding_agents_pb"
import type { Room } from "@rpc/letterati/v1/rooms_pb"
import { Button, buttonVariants } from "@/ui/button"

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
  const { turn, requests, stopping, spaceId, spaceName, directory, problem, away, revision } =
    coding
  const who = personOf(coding)
  const people = faces(room, agents)
  const several = people.length > 1
  const { who: agent, ...rest } = useMembers(room, agents, archived)
  const { present, working, next, stuck, replaced, status } = rest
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
      nudge={nudging}
      // Where it waits for somebody else, it is not at work.
      work={{ turns, draw, by: who, busy }}
      head={
        <>
          <h1 className={cn("ui-strong min-w-0 truncate", several && "max-md:flex-1")}>{topic}</h1>
          <p
            title={directory}
            className={cn(
              "label ml-auto max-w-1/2 min-w-16 shrink truncate text-right text-muted-foreground",
              // Two portraits and the way to stop them leave no room for it.
              several && "max-md:hidden",
            )}
          >
            <span className="md:hidden">{last(directory)}</span>
            <span className="max-md:hidden">
              {spaceName} · {short(directory)}
            </span>
          </p>
          {several && (working || next || (turn && !stopping)) && <Stop id={id} />}
          <Present room={room} people={people} nudge={nudging} />
          <RoomDialog room={room} archived={archived} people={people} agents={agents} />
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
            turn && (
              <Doing
                coding={coding}
                turn={turn}
                name={several ? who.name : undefined}
                room={id}
                place={place}
              />
            )
          }
          tools={spaceId && <Works room={id} coding={coding} />}
          send={(text, to, files, all) => say(id, text, to, files, all)}
        />
      )}
    </Conversation>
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

/** What it does now, or what keeps it, and since when; and the way to stop it,
 * where it is not stopped together with somebody else. */
function Doing({
  coding: { requests, stopping, away },
  turn,
  name,
  room,
  place,
}: {
  coding: CodingAgent
  turn: CodingTurn
  /** Where it is not the only one who can be at work. */
  name?: string
  room: string
  place: Place
}) {
  const stop = useMutation({ mutationFn: () => rooms.stop({ roomId: room }) })
  const [request] = requests
  const waits = !stopping && !!request
  const at = !stopping && !waits && !away ? turn.at : undefined
  const since = waits ? request.askedAt : (at?.startedAt ?? turn.startedAt)
  const heard = at?.kind === Kind.HEARD ? place.said(at.event) : undefined
  return (
    <div className="ui -mt-1 flex min-h-8 min-w-0 items-center gap-3 border-b pb-1 max-md:min-h-11">
      <output className="min-w-0 flex-1 truncate">
        {name && <strong className="ui-strong mr-2">{name}</strong>}
        {stopping ? (
          m.coding_stopping()
        ) : waits ? (
          <span className="label bg-waiting px-1.5 py-0.5 text-on-waiting">{m.coding_waits()}</span>
        ) : at ? (
          <Sentence of={words(at, place.directory, heard)} />
        ) : (
          (away ? m.coding_was_working : m.coding_working)()
        )}
      </output>
      {stop.error && (
        <span role="alert" className="label text-stuck">
          {m.models_failed()}
        </span>
      )}
      {since && !away && (
        <span className="label shrink-0 text-muted-foreground">
          <Elapsed key={timestampMs(since)} from={timestampMs(since)} />
        </span>
      )}
      {!stopping && !name && (
        <Button
          variant="outline"
          size="sm"
          className="max-md:h-11 pointer-coarse:h-11"
          disabled={stop.isPending}
          onClick={() => stop.mutate()}
        >
          <CircleStop />
          {m.room_stop()}
        </Button>
      )}
    </div>
  )
}

/** What it works with. The machine is asked what there is to choose from once
 * one wants to, or when this browser has not seen yet what applies there. */
function Works({ room, coding }: { room: string; coding: CodingAgent }) {
  const { vendor, spaceId, settings, own } = coding
  const [open, setOpen] = useState(false)
  const known = remembered(choices.use(), spaceId, nameOf(vendor), settings?.model ?? "")
  const { standing, error } = useStanding(room, coding, open || !known)
  const user = useSpaces().data?.spaces.find((s) => s.id === spaceId)?.place?.user
  const change = useMutation({
    mutationFn: ({ model, effort, free }: Settings) =>
      api.changeCodingAgent({ roomId: room, settings: { model, effort, free } }),
  })
  // Until the core tells of it, what was chosen last is shown.
  const shown = change.isPending
    ? change.variables
    : (settings ?? { model: "", effort: "", free: false })
  return (
    <SettingsLine
      vendor={vendor}
      settings={shown}
      choose={(to) => change.mutate(to)}
      // Where nothing was found out, what is known is all there is.
      offer={standing?.models.length ? standing : known}
      notFree={standing?.notFree}
      own={own}
      user={user}
      onOpen={() => setOpen(true)}
    >
      {error && <p className="ui text-muted-foreground">{m.coding_models_failed()}</p>}
      {change.error && <Why reason={{ text: m.models_failed() }} />}
      <p className="caption text-muted-foreground">{m.coding_next_turn()}</p>
    </SettingsLine>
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
