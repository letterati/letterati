import { Seal } from "@letterati/react"
import { Link } from "@tanstack/react-router"
import { cn } from "cn"
import { ArrowUp, ChevronRight } from "lucide-react"
import {
  createContext,
  Fragment,
  type ReactNode,
  use,
  useCallback,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
} from "react"

import { CacheUse } from "@/cache-use"
import { Block } from "@/code"
import { Facts } from "@/facts"
import { Code } from "@/coloured"
import { Menu } from "@/coding-menu"
import { span } from "@/elapsed"
import { Files } from "@/files"
import { isSpoken, keptOf } from "@/lib/files"
import { platformName } from "@/lib/im"
import { forwarded, lacking } from "@/lib/lines"
import { locale } from "@/lib/look"
import { briefly, providerName, useModels, written } from "@/lib/models"
import { brief, headed } from "@/lib/head"
import { plain } from "@/lib/plain"
import { portraitOf } from "@/lib/portrait"
import { languageOf } from "@/lib/script"
import { type Stuck, uncut } from "@/lib/stickers"
import {
  at,
  byProgram,
  byWake,
  type Filter,
  follow,
  given,
  type Read,
  type Side,
  type Told,
  useWhole,
} from "@/lib/timeline"
import { when } from "@/lib/when"
import { OneOf } from "@/one-of"
import { Card, pressable } from "@/page"
import { m } from "@/paraglide/messages"
import { ReadFailed } from "@/read-failed"
import { PlaceLink, placeName } from "@/place"
import type { Agent } from "@rpc/letterati/v1/agents_pb"
import {
  type Argument,
  CacheUse_State,
  type ModelCall,
  Occasion,
  type Passage,
  type TimelineCall,
  type TimelineEntry,
  type TimelineHeard,
  TimelineKind as Kind,
  type TimelineRoom,
  type TimelineSaid,
  type TimelineStep,
  type Wake,
  WakeState,
} from "@rpc/letterati/v1/timeline_pb"
import { Quoted } from "@/quoted"
import { Replied, saidBy } from "@/replied"
import { toldReply } from "@/lib/reply"
import { Typed } from "@/sticker"
import type { Reply } from "@rpc/letterati/v1/conversations_pb"
import { Button } from "@/ui/button"
import { Input } from "@/ui/input"

/** What an agent went through, to look at: what woke it, and what it thought, did
 * and said then. All of it is the words of others, and shown as text alone. */
export function Timeline({
  agent,
  filter,
  change,
}: {
  agent: Agent
  filter: Filter
  change(filter: Filter): void
}) {
  const [rooms, setRooms] = useState<TimelineRoom[]>([])
  // The providers' names are read by those who write them.
  useModels()
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-5">
      <Filters
        agent={agent}
        rooms={rooms}
        filter={filter}
        // Whatever one chooses then is looked for from the latest on.
        change={(to) => change({ ...to, step: undefined })}
      />
      <Wakes
        key={JSON.stringify(filter)}
        agent={agent}
        filter={filter}
        known={rooms}
        tell={setRooms}
      />
    </div>
  )
}

const kinds: [Kind, () => string][] = [
  [Kind.UNSPECIFIED, m.timeline_everything],
  [Kind.HEARD, m.timeline_heard],
  [Kind.THOUGHT, m.timeline_thought],
  [Kind.CALL, m.timeline_calls],
  [Kind.SAID, m.timeline_said],
  [Kind.CORE, m.timeline_core],
]

/** Stands for no conversation in particular; no id is like it. */
const all = "all"

function Filters({
  agent,
  rooms,
  filter,
  change,
}: {
  agent: Agent
  rooms: TimelineRoom[]
  filter: Filter
  change(filter: Filter): void
}) {
  const { conversationId, kind = Kind.UNSPECIFIED, until, step } = filter
  return (
    <div className="-mx-2 flex items-center gap-1">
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
        label={m.timeline_what()}
        value={String(kind)}
        choices={kinds.map(([one, name]) => [String(one), name()])}
        choose={(to) => change({ ...filter, kind: Number(to) || undefined })}
      />
      <Until until={until} step={!!step} change={(to) => change({ ...filter, until: to })} />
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
  /** It is read from one step on instead. */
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

/** Whose timeline it is, for all that stands below. */
const Whose = createContext<Agent>(undefined!)

/** The wake that stands around it. */
const Around = createContext<Wake>(undefined!)

/** The step one has come to look at, for a moment. */
const Marked = createContext<number | undefined>(undefined)

/** What the programs of a wake called. */
const Programs = createContext<ReturnType<typeof byProgram>>(new Map())

/** Goes to the step that was asked for, once it is read. */
function useStep(step: number | undefined, read: boolean) {
  const [now, setNow] = useState(step)
  useEffect(() => {
    if (!step || !read) return undefined
    document.querySelector(`[data-step="${step}"]`)?.scrollIntoView({ block: "center" })
    const over = setTimeout(() => setNow(undefined), 2_500)
    return () => clearTimeout(over)
  }, [step, read])
  return now
}

/** The day of a wake stands over it, and is not said again with every step. */
function Time({ of }: { of: TimelineEntry }) {
  const began = new Date(at(use(Around))).toDateString()
  const then = new Date(at(of))
  return (
    <span className="tabular-nums">
      {then.toDateString() === began
        ? then.toLocaleTimeString(locale.get(), { hour: "numeric", minute: "2-digit" })
        : when(at(of))}
    </span>
  )
}

function Wakes({
  agent,
  filter,
  known,
  tell,
}: {
  agent: Agent
  filter: Filter
  known: TimelineRoom[]
  tell(rooms: TimelineRoom[]): void
}) {
  const [{ reading, more, again }] = useState(() => follow(agent.id, filter))
  const { read, failed, busy } = reading.use()
  const { ref, above, up } = useStill(read)
  const marked = useStep(filter.step, !!read)
  const topics = read?.rooms ?? known
  const same = topics.length === known.length && topics.every((r, i) => r.id === known[i]!.id)
  useLayoutEffect(() => {
    if (!same) tell(topics)
  }, [same, topics, tell])
  if (!read) return failed && <ReadFailed again={again} />
  const filtered = !!filter.kind
  const wakes = byWake(read, filtered)
  const trouble = (side: Side) =>
    failed === side && <p className="ui text-stuck">{m.models_failed()}</p>
  return (
    <Whose value={agent}>
      <div ref={ref} className="[overflow-anchor:none]">
        {above && (
          <div className="sticky top-0 z-10 flex h-0 justify-center">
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
        <div className="grid grid-cols-[minmax(0,1fr)] gap-7">
          {wakes.length === 0 && (
            <p className="ui text-muted-foreground">
              {filtered || filter.conversationId || filter.until
                ? m.timeline_nothing()
                : m.timeline_none()}
            </p>
          )}
          {trouble("newer")}
          {read.newer && (
            <More busy={busy === "newer"} read={() => void more("newer")}>
              {m.timeline_newer()}
            </More>
          )}
          <Marked value={marked}>
            {wakes.map((told) => (
              <WakeCard key={told.wake.id} told={told} read={read} more={more} />
            ))}
          </Marked>
          {trouble("older")}
          {read.older && (
            <More busy={busy === "older"} read={() => void more("older")}>
              {m.space_log_more()}
            </More>
          )}
        </div>
      </div>
    </Whose>
  )
}

const More = ({ busy, read, children }: { busy: boolean; read(): void; children: string }) => (
  <Button
    variant="outline"
    className="justify-self-start max-md:h-11"
    disabled={busy}
    onClick={read}
  >
    {children}
  </Button>
)

/** All that an agent did in one exchange, the first wake first, for whoever looks at that
 * somewhere else. */
export function Steps({ agent, read }: { agent: Agent; read: Read }) {
  // The providers' names are read by those who write them.
  useModels()
  return (
    <Whose value={agent}>
      <div className="grid grid-cols-[minmax(0,1fr)] gap-6">
        {byWake(read, false)
          .toReversed()
          .map((told) => (
            // There is no more of it to read.
            <WakeCard key={told.wake.id} told={told} read={read} more={() => {}} placed />
          ))}
      </div>
    </Whose>
  )
}

/** Keeps what one reads where it is when something is added above it, which not
 * every browser does by itself, and none at the very top. What came there
 * unseen is told of until one goes up. */
function useStill(read?: Read) {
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
    const latest = read.newer ? undefined : read.entries[0]?.wake
    if (newest.current !== undefined && latest !== undefined && latest > newest.current)
      setAbove(around.scrollTop >= 8)
    newest.current = latest
  }, [read, look])

  return { ref, above, up: () => box.current!.scrollTo({ top: 0 }) }
}

const link =
  "text-primary underline decoration-border underline-offset-3 wrap-anywhere hover:decoration-current max-md:-my-3 max-md:inline-block max-md:py-3"

function WakeCard({
  told: { wake, entries, before, after },
  read,
  more,
  placed = false,
}: {
  told: Told
  read: Read
  more(side: Side): unknown
  /** Which conversation it was in stands above it already. */
  placed?: boolean
}) {
  const agent = use(Whose)
  const { conversationId, state } = wake
  const room = read.rooms.find((r) => r.id === conversationId)
  const title = why(wake.why, wake.by)
  const word = {
    [WakeState.GOING as number]: m.timeline_going(),
    [WakeState.WAITING]: m.timeline_waiting(),
    [WakeState.STOPPED]: m.timeline_stopped(),
  }[state]
  // Only a step that goes on now has a call that runs.
  const going = state === WakeState.GOING
  const programs = byProgram(entries)
  const within = new Set([...programs.values()].flat())
  return (
    <section data-still aria-label={title} className="grid grid-cols-[minmax(0,1fr)] gap-2.5">
      <header className="flex flex-wrap items-baseline gap-x-3 gap-y-0.5">
        <h2 className="ui-strong wrap-anywhere">{title}</h2>
        <p className="label flex min-w-0 flex-wrap gap-x-3 text-muted-foreground tabular-nums">
          {placed ? null : conversationId === agent.mainConversationId ? (
            <Link to="/agents/$agentId" params={{ agentId: agent.id }} className={link}>
              {m.space_log_alone({ name: agent.name })}
            </Link>
          ) : (
            room && <PlaceLink agentId={agent.id} id={conversationId} of={room} className={link} />
          )}
          <span>{when(at(wake))}</span>
          <span>{m.turn_steps({ count: wake.steps })}</span>
          {word && <span>{word}</span>}
        </p>
      </header>
      <Card>
        {before && <Missing read={() => more("older")}>{m.timeline_before()}</Missing>}
        <Around value={wake}>
          <Programs value={programs}>
            <div className="grid grid-cols-[minmax(0,1fr)] py-1.5">
              {entries
                .filter((entry) => !within.has(entry))
                .map((entry) => (
                  <Entry key={entry.id} entry={entry} all={entries} going={going} />
                ))}
            </div>
          </Programs>
        </Around>
        {after && <Missing read={() => more("newer")}>{m.timeline_after()}</Missing>}
      </Card>
    </section>
  )
}

const Missing = ({ read, children }: { read(): unknown; children: string }) => (
  <button
    type="button"
    onClick={() => void read()}
    className={cn(
      pressable,
      "label min-h-9 w-full border-b px-4.5 text-left text-muted-foreground last:border-t last:border-b-0 max-md:min-h-11",
    )}
  >
    {children}
  </button>
)

/** What woke an agent, or what it heard, in a word. */
function why(what: Occasion, by: string) {
  switch (what) {
    case Occasion.LETTER:
      return m.timeline_why_letter()
    case Occasion.MESSAGE:
      return by ? m.timeline_why_message_of({ name: by }) : m.timeline_why_message()
    case Occasion.NAP:
      return m.timeline_why_nap()
    case Occasion.REMINDER:
      return m.timeline_why_reminder()
    case Occasion.DAILY:
      return m.timeline_why_daily()
    case Occasion.PASS:
      return m.timeline_why_pass()
    case Occasion.COMMAND:
      return m.timeline_why_command()
    case Occasion.PROGRAM:
      return m.timeline_why_program()
    case Occasion.TURN:
      return m.timeline_why_turn({ name: by })
    case Occasion.JOINED:
      return m.timeline_why_joined()
    case Occasion.STOPPED:
      return m.timeline_why_stopped()
    case Occasion.ROOM:
      return m.timeline_why_room()
    case Occasion.RESUMED:
      return m.timeline_why_resumed()
    case Occasion.GOODBYE:
      return m.timeline_why_goodbye()
    case Occasion.MET:
      return m.timeline_why_met()
    case Occasion.NUDGE:
      return m.timeline_why_nudge()
    case Occasion.REACTION:
      return by ? m.timeline_why_reaction_of({ name: by }) : m.timeline_why_reaction()
    case Occasion.EDIT:
      return by ? m.timeline_why_edit_of({ name: by }) : m.timeline_why_edit()
    case Occasion.AWAIT:
      return m.timeline_why_await()
    case Occasion.LISTENER:
      return m.timeline_why_listener()
    case Occasion.AWAY:
      return m.timeline_why_away()
    case Occasion.SELF:
      return m.timeline_why_self()
    default:
      return m.timeline_why_unknown()
  }
}

interface Shown<T> {
  entry: TimelineEntry
  of: T
}

function Entry({
  entry,
  all: others,
  going,
}: {
  entry: TimelineEntry
  all: TimelineEntry[]
  going: boolean
}) {
  const { body } = entry
  switch (body.case) {
    case "heard":
      return <Heard entry={entry} of={body.value} />
    case "step":
      return <Step entry={entry} of={body.value} all={others} going={going} />
    case "call":
      return <Call id={entry.id} call={body.value} />
    case "said":
      return <Said entry={entry} of={body.value} />
    case "note":
      return (
        <Aside label={m.timeline_note()} text={body.value} id={entry.id}>
          {({ body: whole }) => (whole.case === "note" ? whole.value : undefined)}
        </Aside>
      )
    case "summary":
      return (
        <>
          {body.value.model && <Cost of={body.value.model} entry={entry} />}
          <Aside label={m.timeline_summary()} text={body.value.text} id={entry.id}>
            {({ body: whole }) => (whole.case === "summary" ? whole.value.text : undefined)}
          </Aside>
        </>
      )
    default:
      return null
  }
}

/** Everything keeps to the right of the mark at its beginning, so that what was
 * said stands in one line with what was done. */
const row = "grid grid-cols-[1.5rem_minmax(0,1fr)] gap-x-2.5 px-4.5"

const pickHeard: Pick = ({ body }) => (body.case === "heard" ? body.value.text : undefined)

/** What somebody wrote stands there. What the core told is for the agent, and long:
 * it is folded, and needs no name where the wake has it already. */
function Heard({ entry, of }: Shown<TimelineHeard>) {
  const { what, by, text, emoji, files, via, whisper, quote, forwardedFrom, replyTo } = of
  const { why: title } = use(Around)
  const { name } = use(Whose)
  if (what !== Occasion.MESSAGE && what !== Occasion.LETTER)
    return (
      <Aside label={what === title ? m.timeline_note() : why(what, by)} text={text} id={entry.id}>
        {pickHeard}
      </Aside>
    )
  const who = by || m.timeline_you()
  const kept = files.map(keptOf)
  const spoken = isSpoken(kept)
  return (
    <div data-still className={cn(row, "py-1.5")}>
      <div className="col-start-2 grid grid-cols-[minmax(0,1fr)] gap-0.5">
        <p className="label flex flex-wrap gap-x-3 text-muted-foreground">
          <span className="wrap-anywhere">{who}</span>
          {whisper && <span>{m.contact_whispered()}</span>}
          {forwardedFrom && <span className="wrap-anywhere">{forwarded(forwardedFrom, name)}</span>}
          {via && <span>{platformName(via)}</span>}
          <Time of={entry} />
        </p>
        {replyTo && <Answers of={replyTo} agent={name} />}
        {quote && <Quoted of={quote} className="my-1" />}
        {spoken && <Files files={kept} />}
        <Words of={text} emoji={emoji} id={entry.id} className="ui" pick={pickHeard} />
        {!spoken && <Files files={kept} among="records" />}
        {lacking(of).map((one, i) => (
          // oxlint-disable-next-line react/no-array-index-key -- two may be called the same, and they stay as they are
          <p key={i} className="ui text-muted-foreground">
            {one}
          </p>
        ))}
      </div>
    </div>
  )
}

/** The message that one is a reply to, with the name the timeline has for whoever said
 * it. */
function Answers({ of, agent }: { of: Reply; agent: string }) {
  const reply = toldReply(of)
  return <Replied of={reply} by={saidBy(reply, () => of)} agent={agent} className="my-1" />
}

function Said({ entry, of: { text, emoji, files, via, whisper, replyTo } }: Shown<TimelineSaid>) {
  const whose = use(Whose)
  const { name } = whose
  const kept = files.map(keptOf)
  const spoken = isSpoken(kept)
  return (
    <div data-still className={cn(row, "py-1.5")}>
      <Seal {...portraitOf(whose)} size={24} />
      <div className="grid grid-cols-[minmax(0,1fr)] gap-0.5">
        <span className="sr-only">{name}</span>
        {replyTo && <Answers of={replyTo} agent={name} />}
        {spoken && <Files files={kept} />}
        <Words
          of={text}
          emoji={emoji}
          id={entry.id}
          className="message"
          pick={({ body }) => (body.case === "said" ? body.value.text : undefined)}
        />
        {!spoken && <Files files={kept} among="records" />}
        {(via || whisper) && (
          <p className="label text-muted-foreground">
            {whisper ? m.contact_whispered() : platformName(via)}
          </p>
        )}
      </div>
    </div>
  )
}

/** Time as one says it: what is over in a moment not as if it took none. */
const took = (ms: number) =>
  ms < 10_000
    ? m.timeline_seconds({ seconds: Math.max(0.1, Math.round(ms / 100) / 10) })
    : span(Math.round(ms / 1000))

const count = (tokens?: bigint) => (tokens === undefined ? "—" : written(Number(tokens)))

/** What one call of a model was, and what it took. */
function Cost({
  of,
  entry,
  children,
}: {
  of: ModelCall
  entry: TimelineEntry
  children?: ReactNode
}) {
  const { provider, model, effort, tookMs, inputTokens, cachedTokens, outputTokens } = of
  const { for: absent, context, cache } = of
  const { id: agentId } = use(Whose)
  return (
    <p
      data-still
      data-step={entry.id}
      className={cn(
        "caption mt-1.5 flex flex-wrap gap-x-3 border-t pt-2.5 pb-1 text-muted-foreground tabular-nums transition-colors duration-160 first:mt-0 first:border-t-0 first:pt-1.5",
        use(Marked) === Number(entry.id) ? "mx-2.5 bg-accent px-2" : "mx-4.5",
      )}
    >
      <span className="wrap-anywhere">
        {providerName(provider)} · {plain(model)}
        {effort && ` · ${plain(effort)}`}
      </span>
      {absent?.model && (
        <span className="wrap-anywhere">
          {m.timeline_instead({
            model: `${providerName(absent.provider)} · ${plain(absent.model)}`,
            why: briefly(absent.why),
          })}
        </span>
      )}
      <Time of={entry} />
      <span>{m.timeline_took({ time: tookMs > 0 ? took(Number(tookMs)) : "—" })}</span>
      <span>{m.timeline_input({ count: count(inputTokens) })}</span>
      <span>{m.timeline_cached({ count: count(cachedTokens) })}</span>
      <span>{m.timeline_output({ count: count(outputTokens) })}</span>
      {context && (
        <Link
          to="/admin/agents/$agentId/contexts/$contextId"
          params={{ agentId, contextId: context.id }}
          search={{ step: Number(entry.id) }}
          className={link}
        >
          {context.position
            ? m.timeline_context({ number: context.number, position: context.position })
            : m.timeline_context_end({ number: context.number })}
        </Link>
      )}
      {cache && cache.state !== CacheUse_State.FIRST && <CacheUse of={of} alone />}
      {children}
    </p>
  )
}

function Step({
  entry,
  of: { model, cut, sealed, reasoning, text, open },
  all: others,
  going,
}: Shown<TimelineStep> & { all: TimelineEntry[]; going: boolean }) {
  // What came back of one is there before the step is read again.
  const done = new Set(
    others.flatMap(({ id, body }) =>
      id > entry.id && body.case === "call" ? [body.value.id] : [],
    ),
  )
  const waits = open.filter(({ id }) => !done.has(id))
  // The last step of a nap is the summary, which follows it.
  const summed = others.some(
    ({ id, body }) => id === entry.id + 1n && body.case === "summary" && body.value.nap,
  )
  return (
    <>
      {model && (
        <Cost of={model} entry={entry}>
          {cut && <span className="text-fault">{m.timeline_cut()}</span>}
          {sealed && <span>{m.timeline_sealed()}</span>}
        </Cost>
      )}
      {reasoning && (
        <Aside label={m.timeline_reasoning()} text={reasoning} id={entry.id}>
          {({ body }) => (body.case === "step" ? body.value.reasoning : undefined)}
        </Aside>
      )}
      {text && !summed && (
        <Aside label={m.timeline_thought()} text={text} id={entry.id}>
          {({ body }) => (body.case === "step" ? body.value.text : undefined)}
        </Aside>
      )}
      {waits.map((call, i) => (
        <Call
          key={call.id}
          id={entry.id}
          call={call}
          state={
            !going ? m.timeline_no_result() : i === 0 ? m.timeline_running() : m.timeline_queued()
          }
        />
      ))}
    </>
  )
}

/** A line that opens, quieter than what was said. */
function Opens({
  label,
  shows,
  end,
  children,
}: {
  label: ReactNode
  /** The beginning of what is in it. */
  shows: string
  end?: ReactNode
  children: ReactNode
}) {
  const [open, setOpen] = useState(false)
  return (
    <div data-still>
      <button
        type="button"
        aria-expanded={open}
        onClick={() => setOpen(!open)}
        className={cn(
          row,
          pressable,
          "ui min-h-8 w-full items-center py-1 text-left text-muted-foreground max-md:min-h-11 pointer-coarse:min-h-11",
        )}
      >
        <ChevronRight className={cn("size-4 justify-self-center", open && "rotate-90")} />
        <span className="flex min-w-0 items-baseline gap-2.5">
          <span className="max-w-3/5 shrink-0 truncate text-foreground">{label}</span>
          <span className="min-w-0 flex-1 truncate">{!open && shows}</span>
          {end && <span className="label shrink-0">{end}</span>}
        </span>
      </button>
      {open && (
        <div className={cn(row, "pt-1 pb-3")}>
          <div className="col-start-2 grid grid-cols-[minmax(0,1fr)] gap-3">{children}</div>
        </div>
      )}
    </div>
  )
}

type Pick = (entry: TimelineEntry) => Passage | undefined

/** What it wrote for itself, or the core told it. */
const Aside = ({
  label,
  text,
  id,
  children,
}: {
  label: string
  text?: Passage
  id: bigint
  children: Pick
}) => (
  <Opens
    label={label}
    shows={brief(text?.text ?? "")
      .trim()
      .slice(0, 200)}
  >
    <Words of={text} id={id} className="ui" long pick={children} />
  </Opens>
)

/** What fits in a line needs no block of its own, but for what was no argument. */
const fits = ({ name: key, value }: Argument) =>
  !!key && !!value?.text && value.text.length <= 80 && !value.text.includes("\n")

function Call({ id, call, state }: { id: bigint; call: TimelineCall; state?: string }) {
  const { name, arguments: args, result, failed, pictures } = call
  const made = use(Programs).get(call) ?? []
  const short = args.filter(fits)
  const long = args.filter((a) => !fits(a))
  const language = (key: string, text = "") =>
    name === "run_command" && key === "command"
      ? languageOf(plain(text))
      : name === "run_js" && key === "code"
        ? "typescript"
        : undefined
  const same = ({ body }: TimelineEntry) =>
    body.case === "call"
      ? body.value
      : body.case === "step"
        ? body.value.open.find((c) => c.id === call.id)
        : undefined
  return (
    <Opens
      label={<code className="code">{plain(name)}</code>}
      shows={plain(given(call)).slice(0, 200)}
      end={
        (made.length > 0 || failed || state) && (
          <span className="flex gap-3 tabular-nums">
            {made.length > 0 && <span>{m.timeline_program_calls({ count: made.length })}</span>}
            {failed ? <span className="text-fault">{m.timeline_call_failed()}</span> : state}
          </span>
        )
      }
    >
      {short.length > 0 && (
        <dl className="grid grid-cols-[auto_minmax(0,1fr)] items-baseline gap-x-4 gap-y-1">
          {short.map(({ name: key, value }) => (
            <Fragment key={key}>
              <dt className="label text-muted-foreground">{plain(key)}</dt>
              <dd className="code min-w-0 wrap-anywhere">
                <Code language={language(key, value!.text)}>{plain(value!.text)}</Code>
              </dd>
            </Fragment>
          ))}
        </dl>
      )}
      {long.map(({ name: key, value }) => (
        <Printed
          key={key}
          id={id}
          title={plain(key)}
          of={value}
          language={language(key, value?.text)}
          pick={(whole) => same(whole)?.arguments.find((a) => a.name === key)?.value}
        />
      ))}
      {made.length > 0 && (
        <ul aria-label={m.timeline_program()} className="-mx-4.5">
          {made.map(
            ({ id: own, body }) =>
              body.case === "call" && (
                <li key={own}>
                  <Call id={own} call={body.value} />
                </li>
              ),
          )}
        </ul>
      )}
      {result && (
        <Printed
          id={id}
          title={m.timeline_result()}
          of={result}
          pick={(whole) => same(whole)?.result}
        />
      )}
      <Files files={pictures.map(keptOf)} among="records" />
    </Opens>
  )
}

/** The rest of a text that came cut, once somebody asks for it. */
function useRest(id: bigint, of: Passage | undefined, pick: Pick) {
  const [asked, setAsked] = useState(false)
  const whole = useWhole(use(Whose).id, id, asked)
  const text = (whole.data && pick(whole.data)?.text) ?? of?.text ?? ""
  const length = of?.length ?? 0
  return {
    text: plain(text),
    whole: length > 0 && !whole.data && (
      <p className="flex flex-wrap items-center gap-x-3">
        <Quiet disabled={whole.isFetching} press={() => (asked ? whole.refetch() : setAsked(true))}>
          {m.timeline_whole({ count: written(length) })}
        </Quiet>
        {whole.isError && <span className="label text-stuck">{m.timeline_whole_failed()}</span>}
      </p>
    ),
  }
}

const Quiet = ({
  press,
  disabled,
  children,
}: {
  press(): unknown
  disabled?: boolean
  children: string
}) => (
  <Button
    variant="link"
    className="h-6 min-h-0! justify-self-start px-0 font-normal max-md:h-11 pointer-coarse:h-11"
    disabled={disabled}
    onClick={() => void press()}
  >
    {children}
  </Button>
)

function Printed({
  id,
  title,
  of,
  language,
  pick,
}: {
  id: bigint
  title: string
  of?: Passage
  language?: string
  pick: Pick
}) {
  const { text, whole } = useRest(id, of, pick)
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-1">
      <Block title={title} code={text} language={language}>
        {!text && m.timeline_blank()}
      </Block>
      {whole}
    </div>
  )
}

/** Beyond this a text is folded. */
const lines = 8
const characters = 600

function Words({
  id,
  of,
  emoji,
  className,
  long,
  pick,
}: {
  id: bigint
  of?: Passage
  /** The pictures of its custom emoji, where it can have some. */
  emoji?: Stuck[]
  className: string
  /** It was opened, so all of it is to be seen. */
  long?: boolean
  pick: Pick
}) {
  const [open, setOpen] = useState(false)
  const { text: passage, whole } = useRest(id, of, pick)
  if (!passage) return null
  // Only what Letterati told is opened. What somebody wrote has no head here.
  const { head, told, words: text } = long ? headed(passage) : { words: passage }
  const folds = !long && (text.length > characters || text.split("\n").length > lines)
  return (
    <>
      {head && <Facts of={{ ...head, ...told }} />}
      {text && (
        <p
          className={cn(
            className,
            "wrap-anywhere whitespace-pre-wrap",
            folds && !open && "line-clamp-8",
          )}
        >
          {emoji ? <Typed text={whole ? uncut(text) : text} emoji={emoji} /> : text}
        </p>
      )}
      {folds && (
        <Quiet press={() => setOpen(!open)}>{open ? m.timeline_less() : m.timeline_more()}</Quiet>
      )}
      {(open || long) && whole}
    </>
  )
}
