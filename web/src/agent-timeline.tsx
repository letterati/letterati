import { Seal } from "@letterati/react"
import { Link, useNavigate } from "@tanstack/react-router"
import { cn } from "cn"
import { ArrowUp } from "lucide-react"
import {
  memo,
  type ReactNode,
  use,
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from "react"

import { CacheUse } from "@/cache-use"
import { Menu } from "@/coding-menu"
import {
  Back,
  center,
  Column,
  Columns,
  lit,
  ringed,
  stepTo,
  useColumns,
  useOver,
  walk,
} from "@/columns"
import { Figures } from "@/figures"
import { cacheName, fellShort, modelName } from "@/lib/agent-contexts"
import { brief } from "@/lib/head"
import { useModels } from "@/lib/models"
import { plain } from "@/lib/plain"
import { portraitOf } from "@/lib/portrait"
import {
  at,
  byProgram,
  type Filter,
  followWake,
  followWakes,
  given,
  type Listed,
  type Opened,
  type Part,
  partOf,
  partsOf,
  type Side,
} from "@/lib/timeline"
import { timeOf, when } from "@/lib/when"
import { OneOf } from "@/one-of"
import { Options } from "@/options"
import { m } from "@/paraglide/messages"
import { PlaceLink, placeName } from "@/place"
import { ReadFailed } from "@/read-failed"
import {
  Around,
  Became,
  Did,
  Entire,
  InContext,
  Instead,
  isWritten,
  link,
  pickHeard,
  pickNote,
  pickReasoning,
  pickSummary,
  pickThought,
  Programs,
  Said,
  stateOf,
  took,
  waiting,
  Whose,
  why,
  Words,
  Wrote,
} from "@/timeline"
import type { Agent } from "@rpc/letterati/v1/agents_pb"
import {
  type TimelineCall,
  type TimelineEntry,
  type TimelineRoom,
  type TimelineStep,
  type ToldWake,
  type Wake,
  WakesOnly,
  WakeState,
} from "@rpc/letterati/v1/timeline_pb"
import { Button } from "@/ui/button"
import { Input } from "@/ui/input"

/** What an agent went through, to look at: the times it woke, what it heard, thought, did
 * and said in one of them, and all there is to one step of that. It is the words of others,
 * and shown as text alone. */
export function Timeline({
  agent,
  wake,
  step,
  filter,
}: {
  agent: Agent
  /** The wake that is open, and what is read of it, by the first of its entries. */
  wake?: number
  step?: number
  filter: Filter
}) {
  const navigate = useNavigate()
  const [known, setKnown] = useState<Known>({ rooms: [], later: false })
  // Whoever comes by a link finds the wake that it leads to in the list.
  const [entry, setEntry] = useState(step ?? wake)
  // The providers' names are read by those who write them.
  useModels()
  return (
    <Whose value={agent}>
      <Columns
        head={
          <Filters
            agent={agent}
            rooms={known.rooms}
            filter={filter}
            step={entry !== undefined && known.later}
            change={(to) => {
              setEntry(undefined)
              void navigate({
                to: "/admin/agents/$agentId/timeline",
                params: { agentId: agent.id },
                search: searchOf(to),
                replace: true,
              })
            }}
          />
        }
      >
        <Wakes
          key={JSON.stringify([filter, entry])}
          agent={agent}
          filter={filter}
          entry={entry}
          wake={wake === undefined ? undefined : BigInt(wake)}
          step={step === undefined ? undefined : BigInt(step)}
          known={known}
          tell={setKnown}
        />
      </Columns>
    </Whose>
  )
}

/** What the list tells to what stands above it. */
interface Known {
  rooms: TimelineRoom[]
  /** There are later wakes than it has. */
  later: boolean
}

const searchOf = ({ conversationId, only, until }: Filter) => ({
  ...(conversationId && { conversation: conversationId }),
  ...(only && { only }),
  ...(until !== undefined && { until }),
})

const onlys: [WakesOnly, () => string][] = [
  [WakesOnly.UNSPECIFIED, m.timeline_everything],
  [WakesOnly.SAID, m.timeline_only_said],
  [WakesOnly.TROUBLED, m.timeline_only_troubled],
]

/** Stands for no conversation in particular; no id is like it. */
const all = "all"

function Filters({
  agent,
  rooms,
  filter,
  step,
  change,
}: {
  agent: Agent
  rooms: TimelineRoom[]
  filter: Filter
  step: boolean
  change(filter: Filter): void
}) {
  const { conversationId, only = WakesOnly.UNSPECIFIED, until } = filter
  return (
    <div className="flex items-center gap-1 max-lg:-mx-2 lg:min-h-12 lg:border-b lg:px-2.5 lg:py-1.5">
      <OneOf
        label={m.timeline_where()}
        value={conversationId ?? all}
        choices={[
          [all, m.timeline_everywhere()],
          [agent.mainConversationId, m.space_log_alone({ name: agent.name })],
          ...rooms.map((room): [string, string] => [room.id, placeName(room)]),
        ]}
        choose={(to) => change({ ...filter, conversationId: to === all ? undefined : to })}
      />
      <OneOf
        label={m.timeline_only()}
        value={String(only)}
        choices={onlys.map(([one, name]) => [String(one), name()])}
        choose={(to) => change({ ...filter, only: Number(to) || undefined })}
      />
      <Until until={until} step={step} change={(to) => change({ ...filter, until: to })} />
    </div>
  )
}

/** As the field for it writes a time, in the zone of this browser. */
function local(time: number) {
  const then = new Date(time)
  return new Date(time - then.getTimezoneOffset() * 60_000).toISOString().slice(0, 16)
}

/** The time up to which one looks at it. */
function Until({
  until,
  step,
  change,
}: {
  until?: number
  /** The list begins with the wake of one step instead. */
  step: boolean
  change(until?: number): void
}) {
  const [open, setOpen] = useState(false)
  const [now, setNow] = useState(0)
  return (
    <Menu
      label={m.timeline_time()}
      gives
      below={1}
      className="w-72"
      open={open}
      onOpenChange={(to) => {
        setOpen(to)
        setNow(Date.now())
      }}
      shows={
        <span className="truncate">
          {step
            ? m.timeline_from_step()
            : until === undefined
              ? m.timeline_now()
              : m.timeline_until({ time: when(until) })}
        </span>
      }
    >
      <form
        className="grid grid-cols-[minmax(0,1fr)] gap-3 p-3"
        action={(form) => {
          const then = Date.parse(String(form.get("until")))
          if (Number.isNaN(then)) return
          // The whole of the minute that was chosen.
          change(then + 59_999)
          setOpen(false)
        }}
      >
        <label className="grid gap-1.5">
          <span className="label">{m.timeline_until_label()}</span>
          <Input
            name="until"
            type="datetime-local"
            required
            defaultValue={local(until ?? now)}
            max={local(now)}
            className="max-md:h-11"
          />
        </label>
        <div className="flex gap-2">
          <Button type="submit" className="max-md:h-11">
            {m.timeline_show()}
          </Button>
          {(step || until !== undefined) && (
            <Button
              variant="outline"
              className="max-md:h-11"
              onClick={() => {
                change(undefined)
                setOpen(false)
              }}
            >
              {m.chat_newest()}
            </Button>
          )}
        </div>
      </form>
    </Menu>
  )
}

/** The times the agent woke, the latest first, and the one of them that is open. */
function Wakes({
  agent,
  filter,
  entry,
  wake,
  step,
  known,
  tell,
}: {
  agent: Agent
  filter: Filter
  entry?: number
  wake?: bigint
  step?: bigint
  known: Known
  tell(known: Known): void
}) {
  const [{ reading, more, again }] = useState(() => followWakes(agent.id, filter, entry))
  const { read, failed, busy } = reading.use()
  const { ref, above, up } = useStill(read)
  const columns = useColumns()
  const rooms = read?.rooms ?? known.rooms
  const later = !!read && read.after > 0n
  const same =
    later === known.later &&
    rooms.length === known.rooms.length &&
    rooms.every((r, i) => r.id === known.rooms[i]!.id)
  useLayoutEffect(() => {
    if (!same) tell({ rooms, later })
  }, [same, rooms, later, tell])
  // It wakes again meanwhile, but what somebody reads is not to be taken away for that.
  const [opened, setOpened] = useState<bigint>()
  const first = read?.of || read?.wakes[0]?.wake?.id
  if (opened === undefined && first !== undefined) setOpened(first)
  if (!read)
    return (
      failed && (
        <div className="lg:col-span-full lg:p-4.5">
          <ReadFailed again={again} />
        </div>
      )
    )
  const chosen = wake ?? opened ?? first
  const trouble = (side: Side) =>
    failed === side && <p className="ui px-4.5 text-stuck">{m.models_failed()}</p>
  return (
    <>
      <Column
        place={1}
        label={m.timeline_wakes()}
        className="[overflow-anchor:none] max-lg:max-h-80 max-lg:overflow-y-auto max-lg:border max-lg:bg-card"
        onKeyDown={(event) => walk(event, columns > 1)}
      >
        <div ref={ref}>
          {above && (
            <div className="sticky top-2 z-10 flex h-0 justify-center">
              <Button
                variant="outline"
                // By night an outlined button lets through what is behind it, unless told not to.
                className="bg-card shadow-md max-md:h-11 dark:bg-card dark:hover:bg-muted"
                onClick={up}
              >
                <ArrowUp />
                {m.timeline_new()}
              </Button>
            </div>
          )}
          {trouble("newer")}
          {read.after > 0n && (
            <More busy={busy === "newer"} read={() => void more("newer")}>
              {m.timeline_newer()}
            </More>
          )}
          {read.wakes.length === 0 && !read.before && (
            <p className="ui px-4.5 py-3 text-muted-foreground">
              {filter.only || filter.conversationId || filter.until
                ? m.timeline_nothing()
                : m.timeline_none()}
            </p>
          )}
          {read.wakes.map((told) => (
            <OneOfThem
              key={told.wake!.id}
              agent={agent}
              filter={filter}
              told={told}
              room={read.rooms.find((r) => r.id === told.wake!.conversationId)}
              chosen={told.wake!.id === chosen}
            />
          ))}
          {trouble("older")}
          {read.before > 0n && (
            <More busy={busy === "older"} read={() => void more("older")}>
              {m.space_log_more()}
            </More>
          )}
        </div>
      </Column>
      {chosen !== undefined && (
        <OneWake
          key={chosen}
          agent={agent}
          filter={filter}
          id={chosen}
          step={step}
          rooms={read.rooms}
        />
      )}
    </>
  )
}

const More = ({ busy, read, children }: { busy: boolean; read(): void; children: string }) => (
  <div className="p-3">
    <Button variant="outline" className="w-full max-md:h-11" disabled={busy} onClick={read}>
      {children}
    </Button>
  </div>
)

const states: Partial<Record<WakeState, string>> = {
  [WakeState.GOING]: "text-done",
  [WakeState.WAITING]: "text-caution",
}

/** How a wake stands and that something went wrong in it, which is what one looks for. */
const Stands = ({ of: { state, troubles } }: { of: Wake }) => (
  <>
    {stateOf(state) && <span className={states[state]}>{stateOf(state)}</span>}
    {troubles > 0 && <span className="text-fault">{m.timeline_troubles({ count: troubles })}</span>}
  </>
)

const oneLine = (text: string) => plain(text).trim().replaceAll(/\s+/g, " ")

/** One of the wakes: why, when, and what was heard and said in it. */
const OneOfThem = memo(function OneOfThem({
  agent,
  filter,
  told: { wake, heard, said },
  room,
  chosen,
}: {
  agent: Agent
  filter: Filter
  told: ToldWake
  room?: TimelineRoom
  chosen: boolean
}) {
  const { id, by, steps, messages } = wake!
  return (
    <Link
      to="/admin/agents/$agentId/timeline"
      params={{ agentId: agent.id }}
      search={{ ...searchOf(filter), wake: Number(id) }}
      replace
      resetScroll={false}
      data-still
      data-line={String(id)}
      aria-current={chosen || undefined}
      className={cn("ui grid gap-0.5 border-b px-4.5 py-2.5", ringed, lit(chosen))}
    >
      <span className="flex items-baseline justify-between gap-3">
        <span className="ui-strong min-w-0 truncate">{why(wake!.why, by)}</span>
        <span className="label shrink-0 text-muted-foreground tabular-nums">
          {when(at(wake!), "short")}
        </span>
      </span>
      {heard && <span className="truncate">{oneLine(brief(heard))}</span>}
      {said && (
        <span className="flex min-w-0 items-center gap-1.5 text-muted-foreground">
          <Seal {...portraitOf(agent)} size={16} />
          <span className="truncate">{oneLine(said)}</span>
        </span>
      )}
      <span className="label flex gap-x-3 text-muted-foreground tabular-nums">
        {room && <span className="min-w-0 truncate">{placeName(room)}</span>}
        <span className="shrink-0">{m.turn_steps({ count: steps })}</span>
        {messages > 1 && (
          <span className="shrink-0">{m.timeline_messages({ count: messages })}</span>
        )}
        <Stands of={wake!} />
      </span>
    </Link>
  )
})

/** Where one comes to in a wake: at what runs now, or else at the last that was said. */
const begins = (parts: Part[], { state }: Wake) =>
  (state === WakeState.GOING
    ? parts.findLast(({ entry }) => entry.body.case === "step")
    : parts.findLast(({ did }) => did.some((e) => e.body.case === "said"))) ?? parts.at(-1)

/** What the agent went through in one wake, the oldest first, and what is read of that. */
function OneWake({
  agent,
  filter,
  id,
  step,
  rooms,
}: {
  agent: Agent
  filter: Filter
  id: bigint
  step?: bigint
  rooms: TimelineRoom[]
}) {
  const [{ reading, again }] = useState(() => followWake(agent.id, id))
  const { read, whole, failed } = reading.use()
  const columns = useColumns()
  const navigate = useNavigate()
  const [troubled, setTroubled] = useState(false)
  const every = useMemo(() => partsOf(read?.entries ?? []), [read])
  const programs = useMemo(() => byProgram(read?.entries ?? []), [read])
  const only = troubled && every.some((p) => p.troubled)
  const parts = useMemo(() => (only ? every.filter((p) => p.troubled) : every), [every, only])

  // The step that one came to stays when the agent goes on to others.
  const [opened, setOpened] = useState<bigint>()
  if (opened === undefined && read && whole) setOpened(begins(every, read.wake)?.id ?? id)
  const wanted = step === undefined ? undefined : partOf(every, step)
  const asked = wanted && parts.includes(wanted) ? wanted : undefined
  const chosen =
    asked ?? (columns === 3 ? (parts.find((p) => p.id === opened) ?? parts[0]) : undefined)

  const list = useRef<HTMLDivElement>(null)
  const there = !!read && !!whole
  useEffect(() => {
    if (!there || columns === 1) return
    const box = list.current?.parentElement
    center(box, list.current?.querySelector<HTMLElement>("[aria-current]"))
    // oxlint-disable-next-line react/exhaustive-effect-dependencies -- only when there is something else to look at, and not at each step one goes on to
  }, [there, only, columns])

  const now = useRef({ columns, filter })
  useEffect(() => {
    now.current = { columns, filter }
  })
  // It stays the same, so that of many steps only two are drawn anew.
  const open = useCallback(
    (to?: bigint) =>
      void navigate({
        to: "/admin/agents/$agentId/timeline",
        params: { agentId: agent.id },
        search: {
          ...searchOf(now.current.filter),
          wake: Number(id),
          ...(to !== undefined && { step: Number(to) }),
        },
        ...stepTo(now.current.columns, to !== undefined),
      }),
    [navigate, agent.id, id],
  )
  const { covered, close } = useOver(chosen && String(chosen.id), list, open)

  if (!read)
    return (
      failed && (
        <div className="lg:col-start-2 lg:row-start-1 lg:border-l lg:p-4.5">
          <ReadFailed again={again} />
        </div>
      )
    )
  const { wake, entries } = read
  const detail = chosen && (
    <Entire value>
      <Detail part={chosen} entries={entries} />
    </Entire>
  )
  return (
    <Around value={wake}>
      <Programs value={programs}>
        <Column
          place={2}
          label={why(wake.why, wake.by)}
          className="max-lg:border max-lg:bg-card"
          inert={covered}
          onKeyDown={(event) => walk(event, columns === 3)}
          head={
            <Title
              of={wake}
              room={rooms.find((r) => r.id === wake.conversationId)}
              only={only}
              set={(to) => {
                setTroubled(to)
                // The address names what one reads, so not what is no longer in the list.
                if (to && asked && !asked.troubled) open()
              }}
            />
          }
        >
          <div ref={list}>
            {parts.map((part) => (
              <div key={part.id} className="border-b last:border-b-0">
                <OnePart
                  part={part}
                  entries={entries}
                  chosen={part === chosen}
                  opens={columns === 1}
                  open={open}
                />
                {columns === 1 && part === chosen && (
                  <>
                    <Heading of={part} />
                    {detail}
                  </>
                )}
              </div>
            ))}
            {!whole && failed && (
              <div className="px-4.5 py-3">
                <ReadFailed again={again} />
              </div>
            )}
          </div>
        </Column>
        {columns > 1 && chosen && (
          <Column
            // Each is read from its beginning.
            key={chosen.id}
            place={3}
            label={nameOf(chosen, wake)}
            head={
              <Heading of={chosen} alone>
                {columns === 2 && <Back label={m.timeline_back()} close={close} />}
              </Heading>
            }
            onKeyDown={(event) => {
              if (columns === 2 && event.key === "Escape") close()
            }}
          >
            {detail}
          </Column>
        )}
      </Programs>
    </Around>
  )
}

/** What a wake was, and where. */
function Title({
  of,
  room,
  only,
  set,
}: {
  of: Wake
  room?: TimelineRoom
  only: boolean
  set(only: boolean): void
}) {
  const agent = use(Whose)
  const { conversationId, steps, troubles, state } = of
  const time = of.end ? at({ at: of.end }) - at(of) : 0
  return (
    <div className="flex min-h-13 flex-wrap items-center justify-between gap-x-4 gap-y-2 max-lg:pb-3 lg:px-4.5 lg:py-2">
      <div className="flex min-w-0 flex-wrap items-baseline gap-x-4 gap-y-0.5">
        <h2 className="ui-strong wrap-anywhere">{why(of.why, of.by)}</h2>
        <p className="label flex min-w-0 flex-wrap gap-x-3 text-muted-foreground tabular-nums">
          {conversationId === agent.mainConversationId ? (
            <Link to="/agents/$agentId" params={{ agentId: agent.id }} className={link}>
              {m.space_log_alone({ name: agent.name })}
            </Link>
          ) : (
            room && <PlaceLink agentId={agent.id} id={conversationId} of={room} className={link} />
          )}
          <span>{when(at(of))}</span>
          <span>{m.turn_steps({ count: steps })}</span>
          {time >= 1000 && state !== WakeState.GOING && (
            <span>{m.timeline_took({ time: took(time) })}</span>
          )}
          <Stands of={of} />
        </p>
      </div>
      {troubles > 0 && (
        <Options
          label={m.timeline_which_steps()}
          value={only ? "troubled" : "all"}
          options={[
            ["all", m.contexts_all_steps()],
            ["troubled", m.timeline_troubled_steps()],
          ]}
          onChange={(to) => set(to === "troubled")}
        />
      )}
    </div>
  )
}

/** What a part of a wake is called. */
function nameOf({ entry: { id, body } }: Part, wake: Wake) {
  switch (body.case) {
    case "step":
      return m.timeline_step({ step: String(id) })
    case "heard":
      // What woke it has its name above already.
      return !isWritten(body.value) && body.value.what === wake.why
        ? m.timeline_note()
        : why(body.value.what, body.value.by)
    case "summary":
      return m.timeline_summary()
    case "call":
      return plain(body.value.name)
    default:
      return m.timeline_note()
  }
}

const said = ({ body }: TimelineEntry) => (body.case === "said" ? [body.value] : [])

/** One thing in a wake as a line of its list. Of a step it has the beginning of what was
 * thought, what was called, and all that was said; its figures only where they are not as
 * they should be. */
const OnePart = memo(function OnePart({
  part,
  entries,
  chosen,
  opens,
  open,
}: {
  part: Part
  entries: TimelineEntry[]
  chosen: boolean
  /** It opens where it is, and shuts again. */
  opens: boolean
  open(to?: bigint): void
}) {
  const wake = use(Around)
  const { id, entry } = part
  const { body } = entry
  return (
    <button
      type="button"
      data-line={String(id)}
      aria-current={chosen || undefined}
      aria-expanded={opens ? chosen : undefined}
      onClick={() => open(chosen && opens ? undefined : id)}
      className={cn(
        "ui flex min-h-9 w-full items-baseline gap-3 px-4.5 py-2 text-left pointer-coarse:min-h-11",
        ringed,
        lit(chosen),
      )}
    >
      <span
        title={when(at(entry))}
        className="label w-11 shrink-0 text-muted-foreground tabular-nums"
      >
        {timeOf(at(entry))}
      </span>
      <span className="grid min-w-0 flex-1 grid-cols-[minmax(0,1fr)] gap-1">
        {body.case === "step" ? (
          <StepLine part={part} of={body.value} entries={entries} />
        ) : body.case === "heard" && isWritten(body.value) ? (
          <>
            <span className="label text-muted-foreground">
              {plain(body.value.by) || m.timeline_you()}
            </span>
            <Told text={body.value.text?.text} files={body.value.files.length} />
          </>
        ) : (
          <Line name={nameOf(part, wake)}>
            {body.case === "heard"
              ? body.value.text?.text
              : body.case === "note"
                ? body.value.text
                : body.case === "summary"
                  ? body.value.text?.text
                  : undefined}
          </Line>
        )}
      </span>
    </button>
  )
})

const Line = ({ name, children = "" }: { name: ReactNode; children?: string }) => (
  <span className="flex min-w-0 items-baseline gap-2.5">
    <span className="max-w-3/5 shrink-0 truncate">{name}</span>
    <span className="min-w-0 flex-1 truncate text-muted-foreground">
      {oneLine(brief(children)).slice(0, 300)}
    </span>
  </span>
)

/** What was written or said, as much of it as is needed to know it again. */
const Told = ({ text = "", files }: { text?: string; files: number }) => (
  <>
    {text && (
      <span className="line-clamp-4 wrap-anywhere whitespace-pre-wrap">
        {plain(text)
          .trim()
          .replaceAll(/\n\s*\n/g, "\n")}
      </span>
    )}
    {files > 0 && (
      <span className="label text-muted-foreground">{m.turn_files({ count: files })}</span>
    )}
  </>
)

function StepLine({
  part: { id, did },
  of,
  entries,
}: {
  part: Part
  of: TimelineStep
  entries: TimelineEntry[]
}) {
  const agent = use(Whose)
  const programs = use(Programs)
  const { model, cut, text, reasoning } = of
  const thought = text?.text ?? reasoning?.text
  const waits = waiting(use(Around), id, of, entries)
  const short = !!model && fellShort(model.cache)
  const call = (one: TimelineCall, state?: string) => {
    const made = programs.get(one) ?? []
    return (
      <span key={one.id} className="flex min-w-0 items-baseline gap-2.5">
        <code className="code max-w-3/5 shrink-0 truncate">{plain(one.name)}</code>
        <span className="min-w-0 flex-1 truncate text-muted-foreground">
          {plain(given(one)).slice(0, 300)}
        </span>
        {(made.length > 0 || one.failed || one.held || state) && (
          <span className="label shrink-0 text-muted-foreground">
            <Became made={made} of={one} state={state} />
          </span>
        )}
      </span>
    )
  }
  return (
    <>
      {thought && (
        <span className="truncate text-muted-foreground">{oneLine(thought).slice(0, 300)}</span>
      )}
      {did.map((entry) =>
        entry.body.case === "call" ? (
          call(entry.body.value)
        ) : entry.body.case === "said" ? (
          <span key={entry.id} className="flex min-w-0 items-start gap-2 py-0.5">
            <Seal {...portraitOf(agent)} size={20} />
            <span className="grid min-w-0 flex-1 gap-0.5">
              <span className="sr-only">{agent.name}</span>
              {said(entry).map((one) => (
                <Told key="said" text={one.text?.text} files={one.files.length} />
              ))}
            </span>
          </span>
        ) : (
          entry.body.case === "summary" &&
          !thought && (
            <Line key={entry.id} name={m.timeline_summary()}>
              {entry.body.value.text?.text}
            </Line>
          )
        ),
      )}
      {waits.map((one) => call(one.call, one.state))}
      {!thought && did.length === 0 && waits.length === 0 && (
        <span className="text-muted-foreground">{m.timeline_silent()}</span>
      )}
      {(cut || short || model?.for?.model) && (
        <span className="label flex flex-wrap gap-x-3 text-muted-foreground">
          {cut && <span className="text-fault">{m.timeline_cut()}</span>}
          {short && <span className="text-caution">{cacheName(model, true)}</span>}
          <Instead of={model?.for} />
        </span>
      )}
    </>
  )
}

/** What one part is, when it was, and the way to the context that it was asked in. */
function Heading({
  of,
  alone = false,
  children,
}: {
  of: Part
  /** It heads a column, and does not stand below the line that says what it is. */
  alone?: boolean
  children?: ReactNode
}) {
  const wake = use(Around)
  const { id, entry } = of
  const { body } = entry
  const model = body.case === "step" || body.case === "summary" ? body.value.model : undefined
  return (
    <div className={cn("flex items-center gap-2 px-4.5", alone ? "min-h-13 py-2" : "pt-1 pb-0.5")}>
      {children}
      <div className="flex min-w-0 flex-1 flex-wrap items-baseline gap-x-4 gap-y-0.5">
        <h2 className="ui-strong wrap-anywhere">{nameOf(of, wake)}</h2>
        <span className="label text-muted-foreground tabular-nums">{when(at(entry))}</span>
      </div>
      {model && (
        <span className="label shrink-0">
          <InContext of={model} step={id} />
        </span>
      )}
    </div>
  )
}

const Section = ({
  title,
  end,
  children,
}: {
  title: ReactNode
  end?: ReactNode
  children: ReactNode
}) => (
  <section className="grid grid-cols-[minmax(0,1fr)] gap-2.5 border-t pt-3.5 first:border-t-0 first:pt-0">
    <h3 className="label flex justify-between gap-3 text-muted-foreground">
      {title}
      {end}
    </h3>
    {children}
  </section>
)

const prose = "ui max-w-[46em]"

/** All there is to one part of a wake, with nothing folded. */
function Detail({ part: { id, entry, did }, entries }: { part: Part; entries: Opened["entries"] }) {
  const { body } = entry
  const wake = use(Around)
  const programs = use(Programs)
  const inside = "grid grid-cols-[minmax(0,1fr)] gap-3.5 px-4.5 py-3.5"
  if (body.case === "step") {
    const { model, cut, sealed, reasoning, text } = body.value
    const summed = did.some((e) => e.body.case === "summary")
    const call = (own: bigint, one: TimelineCall, state?: string) => {
      const made = programs.get(one) ?? []
      return (
        <Section
          key={one.id}
          title={<code className="code text-foreground">{plain(one.name)}</code>}
          end={
            (made.length > 0 || one.failed || one.held || state) && (
              <Became made={made} of={one} state={state} />
            )
          }
        >
          <Did id={own} call={one} />
        </Section>
      )
    }
    return (
      <div className={inside}>
        {model && (
          <div className="grid gap-3">
            <p className="label flex flex-wrap gap-x-3 text-muted-foreground tabular-nums">
              <span className="wrap-anywhere">
                {modelName(model.provider, model.model)}
                {model.effort && ` · ${plain(model.effort)}`}
              </span>
              <Instead of={model.for} />
              <CacheUse of={model} alone />
              {cut && <span className="text-fault">{m.timeline_cut()}</span>}
              {sealed && <span>{m.timeline_sealed()}</span>}
            </p>
            <Figures of={model} took={model.tookMs > 0 ? took(Number(model.tookMs)) : "—"} />
          </div>
        )}
        {reasoning && (
          <Section title={m.timeline_reasoning()}>
            <Words of={reasoning} id={id} className={prose} pick={pickReasoning} />
          </Section>
        )}
        {text && !summed && (
          <Section title={m.timeline_thought()}>
            <Words of={text} id={id} className={prose} pick={pickThought} />
          </Section>
        )}
        {did.map((e) =>
          e.body.case === "call" ? (
            call(e.id, e.body.value)
          ) : e.body.case === "said" ? (
            <Section key={e.id} title={m.timeline_said()}>
              <Said
                entry={e}
                of={e.body.value}
                className="grid grid-cols-[1.5rem_minmax(0,1fr)] gap-x-2.5"
              />
            </Section>
          ) : (
            e.body.case === "summary" && (
              <Section key={e.id} title={m.timeline_summary()}>
                <Words of={e.body.value.text} id={e.id} className={prose} long pick={pickSummary} />
              </Section>
            )
          ),
        )}
        {waiting(wake, id, body.value, entries).map((one) => call(id, one.call, one.state))}
      </div>
    )
  }
  return (
    <div className={inside}>
      {body.case === "heard" ? (
        isWritten(body.value) ? (
          <div className="grid grid-cols-[minmax(0,1fr)] gap-0.5">
            <Wrote entry={entry} of={body.value} />
          </div>
        ) : (
          <Words of={body.value.text} id={id} className={prose} long pick={pickHeard} />
        )
      ) : body.case === "note" ? (
        <Words of={body.value} id={id} className={prose} long pick={pickNote} />
      ) : body.case === "summary" ? (
        <>
          {body.value.model && <Figures of={body.value.model} />}
          <Words of={body.value.text} id={id} className={prose} long pick={pickSummary} />
        </>
      ) : (
        body.case === "call" && <Did id={id} call={body.value} />
      )}
    </div>
  )
}

/** Keeps what one reads where it is when something is added above it, which not
 * every browser does by itself, and none at the very top. What came there
 * unseen is told of until one goes up. */
function useStill(read?: Listed) {
  const ref = useRef<HTMLDivElement>(null)
  const box = useRef<Element>(undefined)
  const newest = useRef<bigint>(undefined)
  const [above, setAbove] = useState(false)
  /** What is to stay, and where it was. It is the same until one scrolls: what
   * came above it may go on growing there. */
  const still = useRef<{ part: Element; top: number }>(undefined)
  /** Where the page scrolled to by itself. */
  const set = useRef(-1)

  // Every part that can have others put before it has its mark.
  const look = useCallback(() => {
    const edge = box.current!.getBoundingClientRect().top
    const part = [...ref.current!.querySelectorAll("[data-still]")].find(
      (one) => one.getBoundingClientRect().bottom > edge,
    )
    still.current = part && { part, top: part.getBoundingClientRect().top }
  }, [])

  const there = !!read
  useLayoutEffect(() => {
    if (!there) return undefined
    let around = ref.current!.parentElement!
    while (around.parentElement && getComputedStyle(around).overflowY !== "auto")
      around = around.parentElement
    box.current = around
    const scrolled = () => {
      if (around.scrollTop === set.current) return
      set.current = -1
      if (around.scrollTop < 8) setAbove(false)
      look()
    }
    around.addEventListener("scroll", scrolled, { passive: true })
    // What one opens may move it as well, and it stays where it is then.
    const sizes = new ResizeObserver(() => {
      const now = still.current
      if (now?.part.isConnected) now.top = now.part.getBoundingClientRect().top
    })
    sizes.observe(ref.current!)
    return () => {
      around.removeEventListener("scroll", scrolled)
      sizes.disconnect()
    }
  }, [there, look])

  useLayoutEffect(() => {
    if (!read) return
    const around = box.current!
    const was = still.current
    if (was?.part.isConnected) {
      const moved = was.part.getBoundingClientRect().top - was.top
      if (moved) {
        around.scrollTop += moved
        set.current = around.scrollTop
      }
      was.top = was.part.getBoundingClientRect().top
    } else look()
    // Later ones that were asked for are no news.
    const latest = read.after ? undefined : read.wakes[0]?.wake?.id
    if (newest.current !== undefined && latest !== undefined && latest > newest.current)
      setAbove(around.scrollTop >= 8)
    newest.current = latest
  }, [read, look])

  return { ref, above, up: () => box.current!.scrollTo({ top: 0 }) }
}
