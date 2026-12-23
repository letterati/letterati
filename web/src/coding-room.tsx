import { timestampMs } from "@bufbuild/protobuf/wkt"
import { Request } from "@letterati/react"
import { useMutation, useQuery } from "@tanstack/react-query"
import { Link } from "@tanstack/react-router"
import { cn } from "cn"
import { CircleStop } from "lucide-react"
import { type ReactNode, useMemo, useState } from "react"

import { SettingsLine } from "@/coding-settings"
import { Command } from "@/command"
import { Composer } from "@/composer"
import { Conversation } from "@/conversation"
import { Elapsed } from "@/elapsed"
import { api, personOf, type Settings, standingOf, trouble, useStandings } from "@/lib/coding"
import type { Person } from "@/lib/mention"
import { last, short } from "@/lib/path"
import { plain } from "@/lib/plain"
import { api as rooms } from "@/lib/rooms"
import { useSpaces } from "@/lib/spaces"
import { words } from "@/lib/steps"
import { say, saidAt } from "@/lib/talk"
import { useTurns } from "@/lib/turns"
import { Why } from "@/models"
import { m } from "@/paraglide/messages"
import { RoomDialog } from "@/room-dialog"
import { Besides, type Room as Place, Sentence, Turn, Wanted } from "@/turn"
import {
  AnswerRequest_Verdict as Verdict,
  type CodingAgent,
  type CodingProblem,
  CodingProblem_Kind as Problem,
  type CodingRequest,
  CodingStep_Kind as Kind,
  type CodingTurn,
} from "@rpc/letterati/v1/coding_agents_pb"
import type { Room } from "@rpc/letterati/v1/rooms_pb"
import { Button, buttonVariants } from "@/ui/button"
import { Input } from "@/ui/input"

/** A room with a coding agent, where one sees what it does. */
export function CodingRoom({
  room,
  coding,
  archived,
}: {
  room: Room
  coding: CodingAgent
  archived: boolean
}) {
  const { id, topic } = room
  const { turn, requests, spaceId, spaceName, directory, problem, away, revision } = coding
  const who = personOf(coding)
  const turns = useTurns(id)
  const latest = turns?.turns.at(-1)?.id
  const place = useMemo<Place>(
    () => ({ directory, said: (event) => saidAt(id, event) }),
    [id, directory],
  )
  const [request] = requests
  const busy = !!turn && !request && !away
  const facts = { name: who.name, space: spaceName, directory }

  const draw = (of: CodingTurn, live?: Parameters<typeof Turn>[0]["live"]) => (
    <Turn
      turn={of}
      who={who}
      revision={revision}
      room={place}
      live={live}
      trouble={
        of.problem && (
          <Trouble
            {...facts}
            problem={of.problem}
            coding={coding}
            // What there is to do about an older one is long done.
            over={of.id !== latest || !!problem}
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
      who={() => who}
      present={who}
      // Where it waits for somebody else, nobody is at work.
      since={busy ? turn?.startedAt : undefined}
      work={{ turns, draw }}
      head={
        <>
          <h1 className="ui-strong min-w-0 truncate">{topic}</h1>
          <p
            title={directory}
            className="label ml-auto max-w-1/2 min-w-16 shrink truncate text-right text-muted-foreground"
          >
            <span className="md:hidden">{last(directory)}</span>
            <span className="max-md:hidden">
              {spaceName} · {short(directory)}
            </span>
          </p>
          <RoomDialog room={room} archived={archived} people={[who]} agents={[]} />
        </>
      }
      status={archived && m.room_is_archived()}
      trouble={
        <>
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
                <Trouble {...facts} problem={problem} coding={coding} />
              </div>
            )
          )}
        </>
      }
    >
      {spaceId ? (
        <Composer
          draft={`rooms/${id}`}
          name={who.name}
          hue={who.hue}
          working={busy}
          placeholder={turn ? m.chat_say_more() : m.chat_say({ name: who.name })}
          above={turn && <Doing coding={coding} turn={turn} room={id} place={place} />}
          tools={<Works room={id} coding={coding} />}
          send={(text) => say(id, text)}
        />
      ) : (
        <Note text={m.coding_space_gone({ space: spaceName })}>
          <Link
            to="/rooms/new"
            className={cn(buttonVariants({ variant: "outline" }), "max-md:h-11")}
          >
            {m.coding_new_room()}
          </Link>
        </Note>
      )}
    </Conversation>
  )
}

const Note = ({ text, children }: { text: string; children?: ReactNode }) => (
  <div className="mb-3 flex flex-wrap items-center gap-x-4 gap-y-2 bg-muted py-2.5 pr-2.5 pl-3.5">
    <p className="ui min-w-60 flex-1 text-pretty wrap-anywhere">{text}</p>
    {children}
  </div>
)

const SpaceLink = ({ id }: { id: string }) => (
  <Link
    to="/admin/spaces/$spaceId"
    params={{ spaceId: id }}
    className={cn(buttonVariants({ variant: "outline" }), "max-md:h-11")}
  >
    {m.coding_open_space()}
  </Link>
)

/** What it does now, or what keeps it, and since when; and the way to stop
 * it. */
function Doing({
  coding: { requests, stopping, away },
  turn,
  room,
  place,
}: {
  coding: CodingAgent
  turn: CodingTurn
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
      {!stopping && (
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

/** What it works with. What there is to choose from is asked for once one
 * wants to. */
function Works({ room, coding }: { room: string; coding: CodingAgent }) {
  const { vendor, spaceId, settings } = coding
  const [open, setOpen] = useState(false)
  const { data, error } = useStandings(spaceId, open)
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
      settings={shown}
      choose={(to) => change.mutate(to)}
      standing={standingOf(data?.standings, vendor)}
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
  problem,
  coding: { spaceId, vendor },
  name,
  space,
  directory,
  over = false,
}: {
  problem: CodingProblem
  coding: CodingAgent
  name: string
  space: string
  directory: string
  /** It is only to be read any more. */
  over?: boolean
}) {
  const { kind } = problem
  const toRun = !over && !!spaceId && (kind === Problem.SIGNED_OUT || kind === Problem.MISSING)
  const { data } = useStandings(spaceId, toRun)
  const standing = standingOf(data?.standings, vendor)
  const command = kind === Problem.MISSING ? standing?.installCommand : standing?.signInCommand
  const { text, todo } = trouble(problem, { name, space, directory })
  const detail = plain(problem.detail)
  return (
    <div
      className={cn("grid grid-cols-[minmax(0,1fr)] gap-1.5", !over && "bg-stuck/8 px-3.5 py-2.5")}
    >
      <p className={cn("ui wrap-anywhere", over ? "text-muted-foreground" : "text-stuck")}>
        {text} {!over && <span className="text-foreground">{todo}</span>}
      </p>
      {detail && (
        <p className="caption max-h-32 overflow-y-auto wrap-anywhere whitespace-pre-wrap text-muted-foreground">
          {detail}
        </p>
      )}
      {toRun && command && <Command>{command}</Command>}
      {!over && kind === Problem.EXCLUSIVE && (
        <div>
          <SpaceLink id={spaceId} />
        </div>
      )}
    </div>
  )
}

/** What waits for the user, one at a time. */
function Asks({
  who,
  request,
  more,
  place,
}: {
  who: Person
  request: CodingRequest
  /** How many wait behind it. */
  more: number
  place: Place
}) {
  const { id, step } = request
  // Of a long one only the beginning is told. Nobody can approve what they
  // have not been shown, so the rest is asked for first.
  const rest = useQuery({
    queryKey: ["coding", "request", id],
    queryFn: async ({ signal }) => (await api.getStep({ id: step }, { signal })).step?.request,
    enabled: !!step,
    staleTime: Infinity,
  })
  const all = step ? rest.data : request
  const { kind, files, name, input, scope } = all ?? request
  const [refusing, setRefusing] = useState(false)
  const [reason, setReason] = useState("")
  const answer = useMutation({
    mutationFn: (verdict: Verdict) =>
      api.answer({ requestId: id, verdict, reason: verdict === Verdict.DENY ? reason.trim() : "" }),
  })
  // It goes when the core tells that it is decided.
  const decide = (verdict: Verdict) => {
    if (!answer.isPending && !answer.isSuccess) answer.mutate(verdict)
  }
  const ask =
    kind === Kind.COMMAND
      ? m.ask_command()
      : kind === Kind.EDIT
        ? m.ask_files({ count: files.length })
        : m.ask_tool({ name: plain(name) })
  const refuse = () => decide(Verdict.DENY)
  if (!all)
    return (
      <Note text={rest.error ? m.step_failed_load() : m.ask_loading()}>
        {rest.error && (
          <Button variant="outline" className="max-md:h-11" onClick={() => void rest.refetch()}>
            {m.first_again()}
          </Button>
        )}
      </Note>
    )
  return (
    <div className="mb-3">
      <Request
        who={who.name}
        ask={
          <>
            {ask}
            {more > 0 && (
              <span className="label ml-3 text-muted-foreground">
                {m.ask_more({ count: more })}
              </span>
            )}
          </>
        }
        primary={refusing ? m.ask_refuse() : m.ask_approve()}
        secondary={!refusing && scope ? m.ask_approve_room() : undefined}
        decline={refusing ? m.ask_back() : m.ask_refuse()}
        onAllow={refusing ? refuse : () => decide(Verdict.APPROVE)}
        onEdit={() => decide(Verdict.APPROVE_ROOM)}
        onDecline={() => setRefusing(!refusing)}
      >
        <div className="grid grid-cols-[minmax(0,1fr)] gap-3 text-foreground">
          {/* However long it is, the buttons stay on the page. */}
          <div
            className={cn(
              "grid grid-cols-[minmax(0,1fr)] gap-3 overflow-y-auto",
              input && kind !== Kind.TOOL ? "max-h-[26dvh]" : "max-h-[40dvh]",
            )}
          >
            <Wanted request={all} room={place} />
          </div>
          {/* Never below the end of a long command, where nobody would see it. */}
          <div className="max-h-[20dvh] overflow-y-auto empty:hidden">
            <Besides request={all} />
          </div>
          {scope && !refusing && (
            <p className="label wrap-anywhere text-muted-foreground">
              {m.ask_scope({ scope: plain(scope) })}
            </p>
          )}
          {refusing && <Reason value={reason} set={setReason} send={refuse} />}
          {answer.error && <Why reason={{ text: m.models_failed() }} />}
        </div>
      </Request>
    </div>
  )
}

function Reason({ value, set, send }: { value: string; set(value: string): void; send(): void }) {
  return (
    <label className="grid gap-1.5">
      <span className="label">{m.ask_reason()}</span>
      <Input
        // oxlint-disable-next-line jsx-a11y/no-autofocus -- one has just asked for it
        autoFocus
        value={value}
        autoComplete="off"
        className="max-md:h-11"
        onChange={(e) => set(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Enter" && !e.nativeEvent.isComposing) send()
        }}
      />
    </label>
  )
}
