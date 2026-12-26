import { timestampMs, type Timestamp } from "@bufbuild/protobuf/wkt"
import { Light, Message, useWords } from "@letterati/react"
import { Link, type LinkProps } from "@tanstack/react-router"
import { cn } from "cn"
import { ArrowDown, ArrowLeft } from "lucide-react"
import {
  Fragment,
  type ReactNode,
  type RefObject,
  useCallback,
  useEffect,
  useLayoutEffect,
  useReducer,
  useRef,
  useState,
} from "react"

import { CodingState, type CodingTurn } from "@rpc/letterati/v1/coding_agents_pb"
import { type Undelivered, Undelivered_Reason as Reason } from "@rpc/letterati/v1/im_pb"
import type { ModelProblem, StandIn } from "@rpc/letterati/v1/models_pb"

import { Elapsed, Late } from "@/elapsed"
import { Files } from "@/files"
import { isSpoken } from "@/lib/files"
import { Written } from "@/letter"
import { api, useAgents } from "@/lib/agents"
import { platformName, useUndelivered } from "@/lib/im"
import { wanted } from "@/lib/aside"
import { type Line, lines, turnOf, viaOf } from "@/lib/lines"
import { named, type Person } from "@/lib/mention"
import { explain, isAboutModel, providerName, useModels } from "@/lib/models"
import { plain } from "@/lib/plain"
import { attending } from "@/lib/presence"
import { discard, older, send, useOutbox, useTalk } from "@/lib/talk"
import { firstUnread, hasUnread, isNews } from "@/lib/unread"
import { behind, type Turns, weave } from "@/lib/weave"
import { clockIn, when } from "@/lib/when"
import { Article } from "@/markdown"
import { Why } from "@/models"
import { Note } from "@/note"
import { Nudge } from "@/nudge"
import { m } from "@/paraglide/messages"
import { Quoted } from "@/quoted"
import { useSeen } from "@/read"
import { Button, buttonVariants } from "@/ui/button"

/** What a coding agent did, to stand among what was said. */
export interface Work {
  /** Nothing until it is known. */
  turns?: Turns
  /** Draws a turn. It is given the portrait whose light it is, if it is the
   * one that runs, whom the words it ended with name, and what lies over its
   * portrait. */
  draw(
    turn: CodingTurn,
    live?: RefObject<HTMLSpanElement | null>,
    to?: string[],
    face?: ReactNode,
  ): ReactNode
  by: Person
  /** Whether it is at work. What it is doing stands in the box one writes
   * in. */
  busy: boolean
}

/** Who can be nudged by the portrait beside what they said, and what does it. */
export interface Nudges {
  near: string[]
  nudge(id: string): Promise<unknown>
}

/** An agent and somebody who is not the user. */
export interface Between {
  agent: Person
  external: Person
}

const still = matchMedia("(prefers-reduced-motion: reduce)")

/** What is said somewhere, and below it the place to say something: with one
 * agent, or in a room. */
export function Conversation({
  id,
  name,
  unread,
  who,
  present,
  since,
  place,
  searching = false,
  farewell = false,
  room = false,
  told = false,
  nudge,
  between,
  back,
  head,
  status,
  trouble,
  work,
  children,
}: {
  id: string
  /** What a screen reader calls it. */
  name: string
  unread: number
  /** Everybody who has ever spoken there. */
  who(id: string): Person
  /** The agent whose light it is: whoever is at work, or was last. */
  present?: Person
  /** Since when they are. */
  since?: Timestamp
  /** The Space they are at work in just now, if they are in one. */
  place?: string
  /** Whether they are searching the web just now. */
  searching?: boolean
  /** Whether they are saying goodbye to the user, whatever they do for it. */
  farewell?: boolean
  /** Several may speak, so that everything said has a name over it. */
  room?: boolean
  /** What is being done stands in the box one writes in. */
  told?: boolean
  nudge?: Nudges
  /** The two whose private chat it is. The user is neither: all they say there is a
   * whisper to the agent. */
  between?: Between
  /** The page this one belongs to. The side leads to every other conversation. */
  back?: Pick<LinkProps, "to" | "params">
  head: ReactNode
  /** What there is to say while nobody is at work. */
  status?: ReactNode
  trouble?: ReactNode
  /** What a coding agent does there, if one is there. It has the width of the
   * page. */
  work?: Work
  /** Where one writes. */
  children: ReactNode
}) {
  const live = useRef<HTMLSpanElement>(null)
  const working = useRef<HTMLSpanElement>(null)
  // An agent and a coding agent can be at work at once, each in its own light.
  // Once nobody is, it goes out where it was.
  const agent = (since || !work?.busy) && present
  const lights = [
    ...(agent ? [{ source: live, hue: agent.hue }] : []),
    ...(work && (work.busy || !agent) ? [{ source: working, hue: work.by.hue }] : []),
  ]
  // Asked to be still, the light is drawn only when the page is: it has to
  // follow the portrait as that scrolls or is moved by what grows.
  const [, draw] = useReducer((n: number) => n + 1, 0)
  const moved = useCallback(() => {
    if (still.matches) draw()
  }, [])
  return (
    <div className="relative isolate grid h-full grid-cols-[minmax(0,1fr)] grid-rows-[auto_minmax(0,1fr)_auto]">
      <Light
        kind="near"
        source={lights}
        name={(agent || work?.by)?.name}
        working={!!since || !!work?.busy}
      />
      <header className="flex h-14 min-w-0 items-center gap-2.5 border-b bg-background px-5 max-md:px-3.5">
        <Link
          {...(back ?? { to: "/" })}
          aria-label={m.nav_back()}
          className={cn(
            buttonVariants({ variant: "ghost", size: "icon" }),
            "-mr-1.5 -ml-2 max-md:size-11",
            !back && "md:hidden",
          )}
        >
          <ArrowLeft />
        </Link>
        {head}
      </header>
      <Said
        id={id}
        name={name}
        unread={unread}
        who={who}
        working={since && present}
        room={room}
        nudge={nudge}
        between={between}
        work={work}
        live={live}
        turning={working}
        moved={moved}
      />
      <footer className="overflow-hidden bg-linear-to-t from-background from-80% px-6 pb-5 [scrollbar-gutter:stable_both-edges] max-md:px-3.5 max-md:pb-3.5">
        <div className={cn("mx-auto", work ? wide : narrow)}>
          <div className="flex min-h-2 items-center gap-2.5 text-muted-foreground">
            <output className="label min-w-0 flex-1 truncate text-foreground">
              {farewell ? (
                <span className="block py-1.5">{m.agent_leaving()}</span>
              ) : since && present && !told ? (
                place ? (
                  m.chat_working_in({ name: present.name, space: place })
                ) : searching ? (
                  m.chat_searching({ name: present.name })
                ) : (
                  m.chat_writing({ name: present.name })
                )
              ) : (
                <span className="block py-1.5 text-muted-foreground empty:hidden">{status}</span>
              )}
            </output>
            {since && present && !told && (
              <span className="label py-1.5">
                <Elapsed from={timestampMs(since)} />
              </span>
            )}
          </div>
          {trouble}
          {children}
        </div>
      </footer>
    </div>
  )
}

const narrow = "max-w-190"
const wide = "max-w-230"

/** Why somebody does not answer. */
export function Trouble({ of }: { of: { id: string; name?: string; problem: ModelProblem }[] }) {
  const [busy, setBusy] = useState(false)
  const agents = useAgents()
  if (of.length === 0) return null
  // Another model for one of them is chosen on its page, if it is not the
  // default that is of no use.
  const own = of.flatMap(({ id, problem }) =>
    isAboutModel(problem) ? (agents?.filter((a) => a.id === id && a.model) ?? []) : [],
  )
  async function again() {
    setBusy(true)
    // Should the core not hear it, the agent tries again on its own.
    await api.tryAgain({}).catch(() => {})
    setBusy(false)
  }
  return (
    <div className="mb-3 flex flex-wrap items-center gap-x-4 gap-y-2 bg-stuck/8 py-2.5 pr-2.5 pl-3.5">
      <div className="grid min-w-60 flex-1 gap-1">
        {of.map(({ id, name, problem }) => (
          <div key={id}>
            {name && <p className="ui-strong">{name}</p>}
            <Why reason={explain(problem)} />
          </div>
        ))}
        <p className="caption text-muted-foreground">{m.first_tries_again()}</p>
      </div>
      <div className="flex max-w-full flex-wrap gap-2">
        {own.map(({ id, name }) => (
          <Link
            key={id}
            to="/admin/agents/$agentId"
            params={{ agentId: id }}
            className={cn(buttonVariants({ variant: "ghost" }), "max-w-full max-md:h-11")}
          >
            <span className="truncate">{m.chat_model_of({ name })}</span>
          </Link>
        ))}
        {own.length < of.length && (
          <Link
            to="/admin/models"
            className={cn(buttonVariants({ variant: "ghost" }), "max-md:h-11")}
          >
            {m.models_title()}
          </Link>
        )}
        <Button
          variant="outline"
          className="max-md:h-11"
          disabled={busy}
          onClick={() => void again()}
        >
          {m.first_again()}
        </Button>
      </div>
    </div>
  )
}

/** Whose model needs the user while a backup answers for it: what is wrong, and what
 * their words go to instead. Those with whom it is the same share a line. */
export function Replaced({ of }: { of: { id: string; name?: string; standIn: StandIn }[] }) {
  const agents = useAgents()
  // The names of the providers come with the models.
  useModels()
  const alike = Map.groupBy(of, ({ standIn: s }) =>
    [s.provider, s.model, s.for, s.problem?.provider, s.problem?.kind].join("\n"),
  )
  return [...alike].map(([key, all]) => {
    const { provider, model, for: main, problem } = all[0]!.standIn
    const why = problem ? explain(problem).text : ""
    const now = `${providerName(provider)} · ${plain(model)}`
    const text = main ? m.stand_in({ why, model: plain(main), now }) : m.stand_in_none({ why, now })
    const names = all.flatMap(({ name }) => name || []).join(m.list_separator())
    const own =
      problem && isAboutModel(problem) && all.length === 1
        ? agents?.find((a) => a.id === all[0]!.id && a.model)
        : undefined
    const link = cn(buttonVariants({ variant: "ghost" }), "max-w-full max-md:h-11")
    return (
      <Note key={key} text={names ? m.stand_in_for({ names, text }) : text}>
        {own ? (
          <Link to="/admin/agents/$agentId" params={{ agentId: own.id }} className={link}>
            <span className="truncate">{m.chat_model_of({ name: own.name })}</span>
          </Link>
        ) : (
          <Link to="/admin/models" className={link}>
            {m.models_title()}
          </Link>
        )}
      </Note>
    )
  })
}

function Said({
  id,
  name,
  unread,
  who,
  working,
  room,
  nudge,
  between,
  work,
  live,
  turning,
  moved,
}: {
  id: string
  name: string
  unread: number
  who(id: string): Person
  working?: Person
  room: boolean
  nudge?: Nudges
  between?: Between
  work?: Work
  live: RefObject<HTMLSpanElement | null>
  /** The portrait beside the turn that runs. */
  turning: RefObject<HTMLSpanElement | null>
  moved(): void
}) {
  const talk = useTalk(id)
  const sent = useOutbox(id)
  const known = lines(talk?.events ?? [], sent)
  // The words wait for the work that led to them, or they would move when it
  // comes.
  const worked = !work || (!!work.turns && !behind(talk?.events[0]?.id, work.turns))
  const { opened: isOpen, from, waits } = useUnread(id, known, unread, !!talk && worked, talk?.more)
  const said = isOpen ? known : []
  const rows = weave(said, !!talk?.more, work?.turns ?? { turns: [], more: false })
  const all = rows.flatMap((row) => row.line ?? [])
  const undelivered = useUndelivered(
    id,
    all.some((line) => !line.own && !!viaOf(line)),
  )
  const { box, body, far, down, scrolled, opened, leave, state } = useScroll(
    all,
    id,
    moved,
    isOpen,
    waits,
    talk?.more,
  )
  useSeen(body, id, unread)
  useWanted(id, rows, talk?.more, work?.turns?.more, leave)
  // A turn belongs to the words it ended with.
  const below = rows.findIndex(
    ({ line }) => from !== undefined && !!line?.event && line.event.id >= from,
  )
  const over = rows[below - 1]?.turn
  const cut = over && turnOf(rows[below]!.line!) === over.id ? below - 1 : below

  // The light stands beside the words they said last, or where the next ones
  // will come.
  const words = useWords()
  const last = all.at(-1)
  const lit =
    working && last?.by === working.id && last.text !== undefined
      ? all.findLastIndex((l) => !l.follows)
      : -1

  /** The last portrait of each, which the Tab key stops at. */
  const reached = new Map<string, string>()
  for (const { line, turn } of nudge ? rows : [])
    if (turn) reached.set(work!.by.id, turn.id)
    else if (!line.own && !line.follows && line.text !== undefined) reached.set(line.by, line.key)
  const face = (one: Person, key: string, className?: string) =>
    nudge?.near.includes(one.id) && (
      <Nudge
        who={one}
        nudge={nudge.nudge}
        reached={reached.get(one.id) === key}
        className={className}
      />
    )

  function drawn({ line, turn }: (typeof rows)[number], at: number) {
    if (turn) {
      const running = turn.state === CodingState.RUNNING
      const end = rows[at + 1]?.line
      const to = end && turnOf(end) === turn.id ? names(end, who) : undefined
      return (
        <Fragment key={turn.id}>
          {work!.draw(
            turn,
            running ? turning : undefined,
            to,
            // In the middle of its line.
            face(work!.by, turn.id, "top-0 pointer-coarse:top-0"),
          )}
        </Fragment>
      )
    }
    const above = rows[at - 1]?.turn
    const i = all.indexOf(line)
    // Several such lines in a row belong together.
    if (line.text === undefined)
      return (
        <div key={line.key} className={cn(i > 0 && all[i - 1]!.text === undefined && "-mt-3")}>
          <Happened line={line} who={who} work={work && !room} between={between} />
        </div>
      )
    if (above && turnOf(line) === above.id)
      return (
        <article
          key={line.key}
          data-news={newsOf(line)}
          aria-label={words.messageFrom(who(line.by).name)}
          // Close to the line of the turn that led to it, and among
          // others under the name in that.
          className={cn("-mt-2", room && "pl-8")}
        >
          <Article>{line.text}</Article>
        </article>
      )
    const follows = line.follows && !above && at !== cut
    return (
      <Row
        key={line.key}
        line={{ ...line, follows }}
        face={!line.own && !follows && face(who(line.by), line.key)}
        who={who}
        room={room || !!work}
        whispers={!!between}
        live={i === lit ? live : undefined}
        undelivered={line.event && undelivered?.get(line.event.id)}
      />
    )
  }

  return (
    <div className="relative min-h-0">
      <div
        ref={box}
        onScroll={() => {
          scrolled()
          moved()
        }}
        className="h-full overflow-y-auto px-6 pt-7 pb-6 [overflow-anchor:none] [scrollbar-gutter:stable_both-edges] max-md:px-3.5 max-md:pt-5"
      >
        {/* oxlint-disable-next-line jsx-a11y/click-events-have-key-events -- it only hears of what the buttons within do, with keys too */}
        <div
          ref={body}
          role="log"
          aria-label={name}
          onClickCapture={opened}
          className={cn(
            "relative mx-auto grid min-h-full grid-cols-[minmax(0,1fr)] content-end gap-5",
            work ? wide : narrow,
          )}
        >
          {talk?.more && state === "failed" && (
            <p className="label text-center text-muted-foreground">{m.chat_older_failed()}</p>
          )}
          {rows.flatMap((row, i) =>
            i === cut ? [<FromHere key="new" />, drawn(row, i)] : [drawn(row, i)],
          )}
          {working && lit < 0 && (
            <Message from={working} unnamed={!room} portraitRef={live}>
              {/* Its line, so that the page does not move when the words come. */}
              <p aria-hidden>{"\u00a0"}</p>
            </Message>
          )}
        </div>
      </div>
      {far && (
        <Button
          variant="outline"
          className="absolute bottom-3 left-1/2 -translate-x-1/2 bg-card shadow-md max-md:h-11"
          onClick={() => down("smooth")}
        >
          <ArrowDown />
          {m.chat_newest()}
        </Button>
      )}
    </div>
  )
}

/** The event of a message somebody else sent, for whoever looks what is on the screen. */
const newsOf = (line: Line) => (isNews(line) ? String(line.event!.id) : undefined)

/** Stands over the first message the user has not seen. */
const FromHere = () => (
  <div data-from-here className="label flex items-center gap-3 text-primary">
    <span className="h-px flex-1 bg-primary/30" />
    {m.chat_new()}
    <span className="h-px flex-1 bg-primary/30" />
  </div>
)

/** Something nobody said: who came and went, what the room is about now or an
 * agent is called, whom the user has paused or had go on, has parted from or met
 * again or nudged, when an agent wakes by itself, and what one took from here to its own
 * conversation or the other way. */
function Happened({
  line: { event, by },
  who,
  work,
  between,
}: {
  line: Line
  who(id: string): Person
  /** Only a coding agent is there. */
  work?: boolean
  between?: Between
}) {
  const body = event!.body
  if (body.case === "pass")
    return (
      <div className="grid gap-1 pl-8 text-muted-foreground">
        <p className="label">
          {body.value.toMain
            ? m.room_passed_on({ name: who(by).name })
            : m.room_passed_in({ name: who(by).name })}
        </p>
        <p className="ui border-l-2 pl-3 wrap-anywhere whitespace-pre-wrap">{body.value.text}</p>
      </div>
    )
  return (
    <p className={cn("label wrap-anywhere text-muted-foreground", !work && "pl-8")}>{what()}</p>
  )

  function what() {
    switch (body.case) {
      case "daily": {
        const at = timestampMs(body.value)
        // It goes along when the user moves, and the clock stays the same.
        const time = clockIn(at, event!.timeZone, true) ?? when(at)
        return m.daily_wakes({ name: who(by).name, time })
      }
      case "named":
        return m.agent_named(body.value)
      case "paused":
        return m.agent_has_paused({ name: who(body.value).name })
      case "resumed":
        return m.agent_has_resumed({ name: who(body.value).name })
      case "parted":
        return m.agent_has_parted({ name: who(body.value).name })
      case "met":
        return m.agent_has_met({ name: who(body.value).name })
      case "joined":
        return by
          ? m.room_joined_by({ name: who(body.value).name, by: who(by).name })
          : m.room_joined({ name: who(body.value).name })
      case "removed":
        return m.room_removed({ name: who(body.value).name })
      case "renamed":
        return m.room_renamed({ topic: body.value })
      case "nudged":
        return m.room_nudged({ name: who(body.value).name })
      case "stopped":
        return work
          ? m.coding_was_stopped()
          : between
            ? m.contact_was_stopped({ name: between.agent.name })
            : m.room_was_stopped()
      case "blocked":
        return m.contact_was_blocked({ name: between?.external.name ?? "" })
      default:
        return null
    }
  }
}

/** Whom a message is for, as it is written to the user. */
const names = ({ to, toAll, toUser }: Line, who: (id: string) => Person) => [
  ...(toAll ? [m.room_everyone()] : []),
  ...to.map((id) => who(id).name),
  ...(toUser ? [m.room_you()] : []),
]

function Row({
  line,
  face,
  who,
  room,
  whispers,
  live,
  undelivered,
}: {
  line: Line
  /** What lies over the portrait. */
  face: ReactNode
  who(id: string): Person
  room: boolean
  whispers: boolean
  live?: RefObject<HTMLSpanElement | null>
  /** It is not on the platform it was for. */
  undelivered?: Undelivered[]
}) {
  const { own, sent, event, follows } = line
  const state = sent && (sent.failed ? "failed" : "sending")
  // Words that name somebody say themselves whom they are for.
  const says = own && named(line.text ?? "", line.to.map(who))
  const to = says && (says.all || says.to.length > 0) ? [] : names(line, who)
  const spoken = isSpoken(line.files)
  // With a name over it, the time stands beside that.
  const dated = line.last || (room && !follows)
  return (
    <div data-news={newsOf(line)} className={cn("relative", follows && "-mt-3")}>
      <Message
        {...(own ? {} : { from: who(line.by), follows, unnamed: !room, portraitRef: live })}
        to={to.length > 0 ? to : undefined}
        whisper={line.whisper || (own && whispers)}
        date={dated ? when(line.at) : undefined}
        via={platformName(viaOf(line))}
        state={state}
      >
        {line.quote && <Quoted of={line.quote} className="my-1" />}
        {/* What was spoken stands below the recording of it. */}
        {spoken && <Files files={line.files} />}
        {event?.body.case === "letter" ? (
          <Written letter={event.body.value} at={line.at} zone={event.timeZone} small />
        ) : own || who(line.by).external ? (
          // What somebody typed is what one sees. Agents write Markdown.
          line.text && <p className="whitespace-pre-wrap">{line.text}</p>
        ) : (
          line.text && <Article>{line.text}</Article>
        )}
        {!spoken && <Files files={line.files} />}
        {line.lacks.map((what, i) => (
          // oxlint-disable-next-line react/no-array-index-key -- two may be called the same, and they stay as they are
          <p key={i} className="ui text-muted-foreground">
            {what}
          </p>
        ))}
      </Message>
      {sent?.gone && <p className="ui mt-1 text-right text-stuck">{m.files_gone()}</p>}
      {undelivered && (
        <NotThere
          all={undelivered}
          agent={who(line.by).name}
          platform={platformName(viaOf(line))}
          at={line.at}
          external={whispers}
        />
      )}
      {sent?.failed && (
        <div className="mt-1 flex justify-end gap-1">
          <Button
            variant="ghost"
            size="sm"
            className="text-muted-foreground max-md:h-11"
            onClick={() => discard(sent.id)}
          >
            {m.chat_discard()}
          </Button>
          {!sent.gone && (
            <Button
              variant="outline"
              size="sm"
              className="max-md:h-11"
              onClick={() => void send(sent)}
            >
              {m.chat_send_again()}
            </Button>
          )}
        </div>
      )}
      {face}
    </div>
  )
}

const lost: Record<Reason, ((of: { platform: string; agent: string }) => string) | undefined> = {
  [Reason.UNSPECIFIED]: undefined,
  [Reason.BLOCKED]: m.im_lost_blocked,
  [Reason.REJECTED]: m.im_lost_rejected,
  [Reason.UNKNOWN]: m.im_lost_unknown,
  [Reason.LATE]: m.im_lost_late,
  [Reason.UNPAIRED]: m.im_lost_unpaired,
  [Reason.DISCONNECTED]: m.im_lost_disconnected,
  [Reason.UNALLOWED]: m.im_lost_unallowed,
  [Reason.GONE]: m.im_lost_gone,
  [Reason.SHUT]: m.im_lost_shut,
}

/** Why something an agent said is not where it was sent. Most is on its way for
 * no longer than a moment, and nothing is said about that. Files are named, and
 * those that did not arrive for one reason together. */
function NotThere({
  all,
  agent,
  platform,
  at,
  external,
}: {
  all: Undelivered[]
  agent: string
  platform: string
  at: number
  /** It was for somebody else than the user. */
  external: boolean
}) {
  const waits = all.some((one) => !lost[one.reason])
  const failed = all.filter((one) => lost[one.reason])
  return (
    <>
      {[...Map.groupBy(failed, (one) => [!one.file, one.reason, one.detail].join())].map(
        ([key, together]) => (
          <div key={key} className="caption mt-0.5 pl-8 wrap-anywhere">
            <p>{together.map((one) => one.file).join(m.list_separator())}</p>
            <p className="text-stuck">
              {(external && together[0]!.reason === Reason.BLOCKED
                ? m.im_lost_blocked_external
                : lost[together[0]!.reason])?.({ platform, agent })}
            </p>
            <p className="text-muted-foreground">{together[0]!.detail}</p>
          </div>
        ),
      )}
      {waits && (
        <Late from={at}>
          <p className="caption mt-0.5 pl-8 text-muted-foreground">{m.im_waits({ platform })}</p>
        </Late>
      )}
    </>
  )
}

/** How far back it looks for the first unread message, in pages of what was said. */
const furthest = 40

/** Where the line over what the user has not seen stands, by the event below it. It is
 * drawn when the conversation is opened, which waits until that message is there, and
 * again above the first that comes while they do not look, unless there still is
 * something unread below it. When all is read it stays, so that they find it again.
 * `waits` says that what is below it is unread. */
function useUnread(id: string, all: Line[], unread: number, known: boolean, more = false) {
  const [opened, setOpened] = useState(false)
  const [from, setFrom] = useState<bigint>()
  const [pages, setPages] = useState(0)
  const first = firstUnread(all, unread)
  const lacks = known && !opened && more && pages < furthest && !hasUnread(all, unread)
  if (known && !opened && !lacks) {
    setOpened(true)
    setFrom(first)
  } else if (opened && first !== undefined && (from === undefined || from < first) && !attending())
    setFrom(first)
  useEffect(() => {
    if (!lacks) return
    older(id).then(
      () => setPages(pages + 1),
      () => setPages(furthest),
    )
  }, [id, lacks, pages])
  return { opened, from, waits: from !== undefined && first !== undefined && from >= first }
}

/** How much of what was read before shows above the line. */
const peek = 88

/** The last thing in it that begins above a place. */
function reading(body: HTMLElement, top: number) {
  const rows = body.children as HTMLCollectionOf<HTMLElement>
  let from = 0
  let to = rows.length
  while (from + 1 < to) {
    const middle = (from + to) >> 1
    if (rows[middle]!.offsetTop <= top) from = middle
    else to = middle
  }
  return rows[from]
}

/** Goes back as far as the turn with the step that is to be shown. The turn opens
 * itself, and the step comes into sight by itself. */
function useWanted(
  id: string,
  rows: ReturnType<typeof weave>,
  more: boolean | undefined,
  moreTurns: boolean | undefined,
  leave: () => void,
) {
  const want = wanted.use()
  const turnId = want?.room === id ? want.turnId : undefined
  const there = rows.some(({ turn }) => turn?.id === turnId)
  const first = rows[0]?.line?.key ?? rows[0]?.turn?.id
  /** From where it was gone back already. */
  const asked = useRef<string>(undefined)
  useEffect(() => {
    if (!turnId) asked.current = undefined
    if (!turnId || more === undefined || moreTurns === undefined) return
    leave()
    if (there || (more && asked.current === first)) return
    asked.current = first
    if (more) older(id).catch(() => wanted.set(undefined))
    // The turns come after the words they stand among.
    else if (!moreTurns) wanted.set(undefined)
  }, [id, turnId, there, first, more, moreTurns, leave])
}

/** Stays with the newest words unless one has gone up to read, and fetches
 * older ones as one comes near the first. Where there is more unread than the page has
 * place for, it begins with that, and stays there while nobody looks. */
function useScroll(
  all: Line[],
  conversation: string,
  moved: () => void,
  isOpen: boolean,
  waits: boolean,
  more = false,
) {
  const box = useRef<HTMLDivElement>(null)
  const body = useRef<HTMLDivElement>(null)
  const stick = useRef(true)
  /** How it was measured last, to tell the reader's scrolling from the page's
   * own growth. */
  const size = useRef("")
  const height = useRef(0)
  const top = useRef<string>(undefined)
  /** Whether there is something unread below the line. */
  const waiting = useRef(false)
  /** What stands at the upper edge, and how far one is in it: all lines break
   * elsewhere once the page is wider or narrower. */
  const edge = useRef<{ row: HTMLElement; part: number }>(undefined)
  const width = useRef(0)
  const [far, setFar] = useState(false)
  const [state, setState] = useState<"idle" | "loading" | "failed">("idle")

  const down = useCallback((behavior: ScrollBehavior = "instant") => {
    box.current?.scrollTo({ top: box.current.scrollHeight, behavior })
  }, [])

  /** Goes to the newest words, or if it holds there, no further than to the line over
   * what is unread. */
  const follow = useCallback(
    (holds: boolean) => {
      const b = box.current!
      const line = body.current!.querySelector("[data-from-here]")
      if (line && holds) {
        const below = line.getBoundingClientRect().top - b.getBoundingClientRect().top
        const to = b.scrollTop + below - peek
        if (to < b.scrollHeight - b.clientHeight) {
          stick.current = false
          b.scrollTo({ top: to, behavior: "instant" })
          return
        }
      }
      down()
    },
    [down],
  )

  useLayoutEffect(() => {
    down()
    const seen = new ResizeObserver(() => {
      const b = box.current!
      size.current = `${b.scrollHeight} ${b.clientHeight}`
      height.current = b.scrollHeight
      const { row, part } = edge.current ?? {}
      if (stick.current) follow(waiting.current && !attending())
      else if (row?.isConnected && width.current !== b.clientWidth)
        b.scrollTop = row.offsetTop + part! * row.offsetHeight
      width.current = b.clientWidth
      moved()
    })
    seen.observe(body.current!)
    seen.observe(box.current!)
    return () => seen.disconnect()
  }, [down, follow, moved])

  const first = all[0]?.key
  const last = all.at(-1)
  // What was added above pushes down what one is reading.
  useLayoutEffect(() => {
    const b = box.current!
    if (top.current !== first && !stick.current) b.scrollTop += b.scrollHeight - height.current
    top.current = first
    height.current = b.scrollHeight
  })
  useLayoutEffect(() => {
    waiting.current = waits
  })
  // The first time there is anything to see.
  useLayoutEffect(() => {
    if (isOpen) follow(true)
  }, [isOpen, follow])
  const said = last?.own ? last.key : undefined
  useEffect(() => {
    if (!said) return
    stick.current = true
    down()
  }, [said, down])

  function scrolled() {
    const b = box.current!
    const off = b.scrollHeight - b.scrollTop - b.clientHeight
    if (size.current === `${b.scrollHeight} ${b.clientHeight}`) stick.current = off < 40
    setFar(off > 240)
    const row = reading(body.current!, b.scrollTop)
    if (row && width.current === b.clientWidth)
      edge.current = { row, part: (b.scrollTop - row.offsetTop) / Math.max(1, row.offsetHeight) }
    if (more && state !== "loading" && b.scrollTop < 400) {
      setState("loading")
      older(conversation).then(
        () => setState("idle"),
        () => setState("failed"),
      )
    }
  }
  const leave = useCallback(() => {
    stick.current = false
  }, [])
  /** What one opens stays under the pointer, and grows downwards. */
  function opened({ target }: { target: EventTarget }) {
    if ((target as Element).closest("[aria-expanded=false], summary")) stick.current = false
  }
  return { box, body, far, down, scrolled, opened, leave, state }
}
