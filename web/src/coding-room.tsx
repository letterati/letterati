import { timestampMs } from "@bufbuild/protobuf/wkt"
import { Link } from "@tanstack/react-router"
import { cn } from "cn"
import { type ReactNode, useMemo } from "react"

import { Aside, Beside, PaneButton, usePane } from "@/aside"
import { Asks } from "@/coding-asks"
import { Compacted, useCompact } from "@/coding-compaction"
import { ContextButton } from "@/coding-context"
import { Steps } from "@/coding-steps"
import { Composer } from "@/composer"
import { Conversation, Trouble as Stuck, type Work } from "@/conversation"
import { Doing, line } from "@/doing"
import { useComers } from "@/joining"
import { look, ofTurn, useView } from "@/lib/aside"
import { offered, personOf, trouble, useStanding } from "@/lib/coding"
import { asLiveStep, LiveKind, useLiveTurn } from "@/lib/live"
import type { Person } from "@/lib/mention"
import { useAgain } from "@/lib/quota"
import { plain } from "@/lib/plain"
import { speakTo } from "@/lib/rooms"
import { useSpaces } from "@/lib/spaces"
import { words } from "@/lib/steps"
import { nudge, say, saidAt } from "@/lib/talk"
import { useTurns } from "@/lib/turns"
import { findFiles } from "@/lib/workplace"
import { Note } from "@/note"
import { m } from "@/paraglide/messages"
import { Present } from "@/present"
import { faces } from "@/faces"
import { backOf, doingOf, nudges, Rests, useMembers } from "@/room"
import { type Room as Place, Sentence, Turn } from "@/turn"
import { Subagent } from "@/subagent"
import { SubagentPages } from "@/subagent-row"
import type { Agent } from "@rpc/letterati/v1/agents_pb"
import {
  type CodingAgent,
  type CodingProblem,
  type CodingTurn,
  CodingProblem_Kind as Problem,
  CodingState as State,
  CodingStep_Kind as Kind,
} from "@rpc/letterati/v1/coding_agents_pb"
import type { Room, RoomMember } from "@rpc/letterati/v1/rooms_pb"
import { Button, buttonVariants } from "@/ui/button"

/** A room with a coding agent, where one sees what it does, and one where it was taken
 * out, where one sees what it did. Agents may be there too, who are shown as in any
 * other room. */
export function CodingRoom({
  room,
  agents,
  archived,
}: {
  room: Room
  agents: Agent[]
  archived: boolean
}) {
  const { id, topic, codingAgent: coding, formerCodingAgents: former } = room
  const { turn, compaction, requests = [], problem, away = false, spaceName = "" } = coding ?? {}
  const directory = coding?.directory ?? room.place?.directory ?? ""
  const who = coding && personOf(coding)
  const people = faces(room, agents)
  const several = people.length > 1
  // Where others are or were, it is said whose it is.
  const named = several || !coding || former.length > 0
  const { who: agent, ...rest } = useMembers(room, agents, archived)
  const { rests, stuck, status } = rest
  // There is one at most beside a coding agent.
  const [working] = rest.working
  const [present] = rest.present
  const programs = [...(coding ? [coding] : []), ...former]
  const program = (of: string) => programs.find((p) => p.id === of) ?? programs[0]!
  const anybody = (of: string) =>
    programs.some((p) => p.id === of) ? personOf(program(of)) : agent(of)
  const speaksTo = people.find((p) => p.id === room.recipient) ?? who ?? people[0]
  // An agent hears the user without it, and where nobody is one can come.
  const writes = !coding || !!coding.spaceId || several
  const nudging = nudges(room, archived, people)
  const turns = useTurns(id)
  const latest = turns?.turns.at(-1)?.id
  const place = useMemo<Place>(
    () => ({ directory, said: (event) => saidAt(id, event) }),
    [id, directory],
  )
  const [request] = requests
  const busy = (!!turn || !!compaction) && !request && !away
  const compact = useCompact(id)
  const tasks = coding?.tasks.length ?? 0
  const pane = usePane(id)
  const { agent: page } = pane
  const ofPage = page && turns?.turns.find((t) => t.id === page.turnId)
  const sender = page && programs.find((p) => p.id === ofPage?.codingAgentId)
  const pages = { opened: page, open: pane.openAgent }
  const view = useView(id)
  const last = turns?.turns.at(-1)
  /** The turn whose steps are seen beside the conversation. */
  const opened =
    pane.tabs && !page && (view.tab ?? "steps") === "steps" ? (view.turn ?? last?.id) : undefined
  // The one that runs is gone on with, also into the next.
  const at = (of: CodingTurn) => ofTurn(of.id === turn?.id ? undefined : of.id)
  function show(of: CodingTurn) {
    look(id, at(of))
    pane.open("steps")
  }
  function showFiles(of: CodingTurn) {
    look(id, { ...at(of), one: true, picked: undefined })
    pane.open("changes")
  }
  function showNow() {
    look(id, ofTurn(undefined, true))
    pane.open("steps")
  }
  const toTasks = () => pane.open("details")
  const comers = useComers(room, `rooms/${id}`, people, agents)
  const movable = offered(useSpaces().data?.spaces ?? []).length > 0
  const facts = { name: who?.name ?? "", space: spaceName, directory }

  const draw: Work["draw"] = (of, live, to, face) => {
    const by = program(of.codingAgentId)
    const left = by.id !== coding?.id
    return (
      <Turn
        face={face}
        turn={of}
        who={personOf(by)}
        named={named || !!to?.length}
        to={to}
        live={live}
        opened={opened === of.id}
        onOpen={() => show(of)}
        onFiles={coding && (() => showFiles(of))}
        trouble={
          of.problem &&
          // While it lasts, it is told at the box one writes in.
          (of.id !== latest || !problem) && (
            <Trouble
              {...facts}
              name={personOf(by).name}
              room={id}
              problem={of.problem}
              coding={left ? { vendor: by.vendor, own: false, spaceId: "" } : coding!}
              // What there is to do about an older one is long done.
              over={left || of.id !== latest}
            />
          )
        }
      />
    )
  }

  const compacted: Work["compacted"] = (of) => {
    const by = program(of.codingAgentId)
    return (
      <Compacted
        of={of}
        who={personOf(by)}
        coding={{ own: false, ...by }}
        waits={!!turn}
        {...facts}
      />
    )
  }

  return (
    <SubagentPages value={pages}>
      <Beside
        pane={pane}
        page={
          page &&
          programs[0] && (
            <Subagent
              at={page}
              turn={ofPage}
              name={personOf(sender ?? programs[0]).name}
              revision={(sender ?? programs[0]).revision}
              tasks={coding?.tasks ?? []}
              roomId={id}
              room={place}
              pane={pane}
            />
          )
        }
        aside={
          <Aside
            room={room}
            archived={archived}
            people={people}
            agents={agents}
            pane={pane}
            turns={turns}
            steps={{
              revision: (of) => (of ? program(of.codingAgentId) : programs[0]!).revision,
              place,
            }}
          />
        }
      >
        <Conversation
          id={id}
          name={topic}
          back={backOf(archived)}
          unread={room.unread}
          draft={writes ? `rooms/${id}` : undefined}
          who={anybody}
          present={rest.present}
          since={working?.workingSince}
          room={named}
          told
          nudge={nudging}
          people={people}
          // Where it waits for somebody else, it is not at work.
          work={{
            turns,
            draw,
            compacted,
            by: (of) => personOf(program(of.codingAgentId)),
            present: who,
            busy,
          }}
          head={
            <>
              <h1 className="ui-strong min-w-0 flex-1 truncate">{topic}</h1>
              {coding?.context && who && (
                <ContextButton
                  name={who.name}
                  room={id}
                  archived={archived}
                  coding={coding}
                  context={coding.context}
                />
              )}
              <Present room={room} people={people} nudge={nudging} />
              <PaneButton pane={pane} />
            </>
          }
          status={(archived || several || !coding) && status}
          trouble={
            <>
              <Stuck of={stuck} />
              {who && request && (
                <Asks
                  key={request.id}
                  who={who}
                  request={request}
                  more={requests.length - 1}
                  place={place}
                />
              )}
              {coding && away ? (
                <Note text={m.coding_away(facts)}>
                  <SpaceLink id={coding.spaceId} />
                </Note>
              ) : (
                coding &&
                problem && (
                  <div className="mb-3">
                    <Trouble {...facts} room={id} problem={problem} coding={coding} />
                  </div>
                )
              )}
            </>
          }
        >
          {coding && !coding.spaceId && (
            <Note text={m.coding_space_gone({ space: spaceName, name: facts.name })}>
              <Link
                to="/rooms/new"
                className={cn(buttonVariants({ variant: "outline" }), "max-md:h-11")}
              >
                {m.coding_new_room()}
              </Link>
              {movable && (
                <Button
                  variant="outline"
                  className="max-md:h-11"
                  onClick={() => pane.open("details")}
                >
                  {m.room_place_new()}
                </Button>
              )}
            </Note>
          )}
          {writes && (
            <Composer
              draft={`rooms/${id}`}
              comers={comers}
              called={anybody}
              near={[id]}
              name={speaksTo?.name ?? m.room_everyone()}
              hue={several || !who ? (busy ? who : working && present)?.hue : who.hue}
              working={busy || !!working}
              people={people}
              recipient={speaksTo?.id}
              speakTo={(one) => speakTo(id, one)}
              find={
                room.place?.spaceId ? (typed, signal) => findFiles(id, typed, signal) : undefined
              }
              nudge={archived ? undefined : (one) => nudge(id, one)}
              encloses={!!who}
              compact={
                who && { name: who.name, open: !!compaction, begin: () => compact.mutateAsync() }
              }
              placeholder={
                (turn || working) && !several
                  ? m.chat_say_more()
                  : speaksTo
                    ? m.chat_say({ name: speaksTo.name })
                    : m.room_say_nobody()
              }
              above={
                turn || compaction || working ? (
                  <AtWork
                    room={id}
                    coding={coding && (turn || compaction) && coding}
                    who={who}
                    named={named}
                    member={working}
                    agent={present}
                    place={place}
                    show={turn && showNow}
                    more={
                      tasks > 0 && (
                        <Button variant="ghost" size="sm" className={beside} onClick={toTasks}>
                          {m.tasks_beside({ count: tasks })}
                        </Button>
                      )
                    }
                  />
                ) : rests ? (
                  <Rests key={rests.until} room={id} of={rests} />
                ) : (
                  // Nobody waits for it and it may go on for days, so it has no light.
                  tasks > 0 && (
                    <div className={line}>
                      <output className="min-w-0 flex-1 truncate text-muted-foreground">
                        {m.tasks_left({ count: tasks })}
                      </output>
                      <Button variant="ghost" size="sm" className={beside} onClick={toTasks}>
                        {m.tasks_show()}
                      </Button>
                    </div>
                  )
                )
              }
              send={(...what) => say(id, ...what)}
            />
          )}
        </Conversation>
      </Beside>
    </SubagentPages>
  )
}

const beside = "-mx-2 text-muted-foreground max-md:h-11 pointer-coarse:h-11"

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
  show,
  more,
}: {
  room: string
  /** The coding agent, if it has a turn or makes its conversation shorter. */
  coding?: CodingAgent
  who?: Person
  /** It is not the only one who can be at work. */
  named: boolean
  member?: RoomMember
  agent?: Person
  place: Place
  /** Shows the step it is at, while it has a turn. */
  show?(): void
  /** The way to what else goes on. */
  more: ReactNode
}) {
  const live = useLiveTurn(coding?.turn?.id)
  if (!coding || !who)
    return (
      member &&
      agent && (
        <Doing room={room} since={member.workingSince} more={more}>
          {doingOf(agent, member)}
        </Doing>
      )
    )
  const { requests, stopping, away, turn, compaction } = coding
  const [request] = requests
  const waits = !stopping && !!request
  if (member && agent && !stopping && !waits && !away) {
    const both = [agent, who].map((p) => p.name).join(m.list_separator())
    const since = [member.workingSince, turn ? turn.startedAt : compaction?.beganAt]
      .flatMap((at) => at ?? [])
      .toSorted((a, b) => timestampMs(a) - timestampMs(b))[0]
    return (
      <Doing room={room} since={since} more={more} show={show}>
        {m.room_at_work({ names: both })}
      </Doing>
    )
  }
  const liveTop = live.filter((it) => !it.parent && !it.settling)
  const liveThought = liveTop.findLast((it) => it.kind === LiveKind.THOUGHT)
  const liveWords = liveTop.findLast(
    (it) => it.kind === LiveKind.WORDS || it.kind === LiveKind.REPLY,
  )
  const at =
    !stopping && !waits && !away
      ? liveThought
        ? asLiveStep(liveThought)
        : (turn?.at ?? (liveWords ? asLiveStep(liveWords) : undefined))
      : undefined
  // Of several that it waits for, none is what it is at.
  const waitsFor =
    at?.kind === Kind.AGENT
      ? (turn?.agents.filter((a) => a.state === State.RUNNING).length ?? 0)
      : 0
  const since = waits
    ? request.askedAt
    : turn
      ? (at?.startedAt ?? turn.startedAt)
      : compaction?.beganAt
  const heard = at?.kind === Kind.HEARD ? place.said(at.event) : undefined
  return (
    // An agent can still be stopped while the coding agent stops already.
    <Doing
      room={room}
      since={away ? undefined : since}
      stops={stopping && !member}
      more={more}
      show={show}
    >
      {named && <strong className="ui-strong mr-2">{who.name}</strong>}
      {stopping ? (
        m.coding_stopping()
      ) : waits ? (
        <span className="label bg-waiting px-1.5 py-0.5 text-on-waiting">{m.coding_waits()}</span>
      ) : !turn && !away ? (
        m.step_compacting()
      ) : at ? (
        waitsFor > 1 ? (
          m.coding_waits_agents({ count: waitsFor })
        ) : (
          <Sentence of={words(at, place.directory, heard)} />
        )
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
  coding: Pick<CodingAgent, "vendor" | "own" | "spaceId"> & Partial<Pick<CodingAgent, "settings">>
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
  const again = useAgain(room, coding, !over && kind === Problem.LIMIT)
  const { text, todo } = trouble(problem, { name, space, directory, again }, coding)
  // As it is by now: it may have been installed since.
  const steps = toRun && standing
  const detail = plain(problem.detail)
  return (
    <div
      className={cn("grid grid-cols-[minmax(0,1fr)] gap-1.5", !over && "bg-stuck/8 px-3.5 py-2.5")}
    >
      <p className={cn("ui wrap-anywhere", over ? "text-muted-foreground" : "text-stuck")}>
        {text} {!over && !steps && <span className="text-foreground">{todo}</span>}
      </p>
      {detail && (
        <p className="remark max-h-32 overflow-y-auto wrap-anywhere whitespace-pre-wrap text-muted-foreground">
          {detail}
        </p>
      )}
      {steps && (
        <Steps standing={steps} spaceId={spaceId}>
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
