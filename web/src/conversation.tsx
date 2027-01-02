import { timestampMs, type Timestamp } from "@bufbuild/protobuf/wkt"
import { Light, Message, useWords } from "@letterati/react"
import { Link, type LinkProps, useNavigate } from "@tanstack/react-router"
import { cn } from "cn"
import { ArrowDown, ArrowLeft, Reply } from "lucide-react"
import {
  type ReactNode,
  type RefObject,
  useCallback,
  useEffect,
  useLayoutEffect,
  useReducer,
  useRef,
  useState,
} from "react"
import { flushSync } from "react-dom"

import {
  type CodingCompaction,
  CodingState,
  type CodingTurn,
} from "@rpc/letterati/v1/coding_agents_pb"
import type {
  Event,
  Invited as InvitedTo,
  Pass,
  Replaced,
} from "@rpc/letterati/v1/conversations_pb"
import { type Undelivered, Undelivered_Reason as Reason } from "@rpc/letterati/v1/im_pb"
import type { ModelProblem } from "@rpc/letterati/v1/models_pb"

import { Elapsed, Late } from "@/elapsed"
import { Files } from "@/files"
import { isSpoken, keptOf } from "@/lib/files"
import { Written } from "@/letter"
import { Keep } from "@/keep"
import { api, nameOf, useAgents } from "@/lib/agents"
import { useKept } from "@/lib/favorites"
import { groupName, standingIn, useGroups } from "@/lib/groups"
import { platformName, useUndelivered } from "@/lib/im"
import {
  forwarded,
  isEdited,
  type Line,
  lines,
  originOf,
  topicOf,
  turnOf,
  viaOf,
} from "@/lib/lines"
import { LiveKind, useLiveTurn } from "@/lib/live"
import { named, type Person } from "@/lib/mention"
import { portraitOf } from "@/lib/portrait"
import { pieces, signed } from "@/lib/marked-lines"
import { placed } from "@/lib/marks"
import { briefly, explain, isAboutModel } from "@/lib/models"
import { plain } from "@/lib/plain"
import { attending } from "@/lib/presence"
import { useAsked } from "@/lib/secrets"
import { untagged } from "@/lib/stickers"
import { addQuote } from "@/lib/quoting"
import { begins, By, pictured, setReply, sought, stickerOf } from "@/lib/reply"
import { discard, older, react, send, useOutbox, useReactions, useTalk } from "@/lib/talk"
import { firstUnread, hasUnread, isNews } from "@/lib/unread"
import { behind, days, type Row as Woven, type Turns, weave } from "@/lib/weave"
import { clockIn, dayNamed, dayOf, timeOf, when } from "@/lib/when"
import { Article } from "@/markdown"
import { useNamed, Why } from "@/models"
import { Nudge } from "@/nudge"
import { type Doable, held, MessageMenu } from "@/message-menu"
import { mending } from "@/mending"
import { m } from "@/paraglide/messages"
import { type Place, PlaceLink } from "@/place"
import { QuoteSelected } from "@/quote-selected"
import { PlaceName } from "@/place-name"
import { Quoted } from "@/quoted"
import { ReactButton, Reactions } from "@/reactions"
import { useSeen } from "@/read"
import { Replied, saidBy } from "@/replied"
import { Secret, Waits } from "@/secret"
import { Typed } from "@/sticker"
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
  /** Draws that a conversation was made shorter for its model, or is to be. */
  compacted(compaction: CodingCompaction): ReactNode
  by(turn: CodingTurn): Person
  /** The one that is there, whose light it is. */
  present?: Person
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

/** Where others are than the user and agents: a private chat, or a group. The user says
 * nothing there that they see. */
type Among = "external" | "group"

const nobody: readonly Person[] = []

const still = matchMedia("(prefers-reduced-motion: reduce)")

/** What is said somewhere, and below it the place to say something: with one
 * agent, or in a room. */
export function Conversation({
  id,
  name,
  unread,
  draft,
  who,
  present = nobody,
  since,
  place,
  searching = false,
  farewell = false,
  room = false,
  told = false,
  nudge,
  people,
  between,
  group,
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
  /** The name by which the words are kept that one writes there, while one can: only
   * then there is something to be a reply. */
  draft?: string
  /** Everybody who has ever spoken there. */
  who(id: string): Person
  /** The agents whose light it is: whoever is at work, or was last. */
  present?: readonly Person[]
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
  /** Those who can be named there, where there are several. */
  people?: Person[]
  /** The two whose private chat it is. The user is neither: all they say there is a
   * whisper to the agent. */
  between?: Between
  /** It is a group on a messaging platform, and whether it ever had several agents. What
   * the user says here is a whisper to one of them, and what they said there is not. */
  group?: { several: boolean }
  /** The page this one belongs to. The side leads to every other conversation. */
  back?: Pick<LinkProps, "to" | "params" | "search">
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
  const [portraits] = useState(() => new Map<string, RefObject<HTMLSpanElement | null>>())
  const working = useRef<HTMLSpanElement>(null)
  const foot = useRef<HTMLElement>(null)
  const navigate = useNavigate()
  const events = useTalk(id)?.events
  /** Where something is entered that was asked for longer ago than the page has read. */
  const apart = (secretId: string) =>
    events?.every(({ body }) => body.case !== "secret" || body.value.id !== secretId)
      ? () => void navigate({ to: "/secrets/$secretId", params: { secretId } })
      : undefined
  /** Where the portrait of an agent stands whose light it is. */
  function live(one: string) {
    const found = portraits.get(one) ?? { current: null }
    portraits.set(one, found)
    return found
  }
  /** Has the next words be a reply to something that was said. */
  function answer({ event, by, own, text = "", files }: Line) {
    const sticker = files.find((f) => f.sticker)
    setReply(draft!, {
      event: String(event!.id),
      by: own ? By.USER : By.MEMBER,
      who: by,
      text: begins(text),
      emoji: event?.body.case === "message" ? event.body.value.emoji.map(keptOf) : undefined,
      files: files.flatMap((f) => (f.sticker ? [] : f.name)),
      sticker: sticker && stickerOf(sticker),
      from: originOf({ event }),
    })
    write()
  }
  /** Quotes a part of it among the next words, which can have several. */
  function quotes({ by, own }: Line, passage: string) {
    const several = people && people.length > 1
    const speaker = several && !own ? people.find((p) => p.id === by) : undefined
    // It is in the field at once, so that whatever is typed next comes below it.
    flushSync(() => addQuote(draft!, passage, speaker, people))
    const field = write()
    if (!field) return
    field.setSelectionRange(field.value.length, field.value.length)
    field.scrollTop = field.scrollHeight
  }
  /** Goes to where one writes. A phone shows its keyboard only for what is touched itself, so
   * not later. */
  function write() {
    const field = foot.current?.querySelector("textarea")
    field?.focus({ preventScroll: true })
    return field
  }
  // Several can be at work at once, each in its own light. Once nobody is, it goes out
  // where it was.
  const lit = since || !work?.busy ? present : nobody
  const lights = [
    ...lit.map(({ id: one, hue }) => ({ source: live(one), hue })),
    ...(work?.present && (work.busy || lit.length === 0)
      ? [{ source: working, hue: work.present.hue }]
      : []),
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
        name={(lit[0] ?? work?.present)?.name}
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
        working={since ? present : nobody}
        room={room}
        nudge={nudge}
        between={between}
        group={group}
        agent={(between?.agent ?? present[0])?.name}
        work={work}
        live={live}
        turning={working}
        moved={moved}
        answer={draft === undefined ? undefined : answer}
        quotes={quotes}
      />
      <footer
        ref={foot}
        className="overflow-hidden bg-linear-to-t from-background from-80% px-6 pb-5 [scrollbar-gutter:stable_both-edges] max-md:px-3.5 max-md:pb-3.5"
      >
        <div className={cn("mx-auto", narrow)}>
          <div className="flex min-h-2 items-center gap-2.5 text-muted-foreground">
            <output className="label min-w-0 flex-1 truncate text-foreground">
              {farewell ? (
                <span className="block py-1.5">{m.agent_leaving()}</span>
              ) : since && present[0] && !told ? (
                place ? (
                  m.chat_working_in({ name: present[0].name, space: place })
                ) : searching ? (
                  m.chat_searching({ name: present[0].name })
                ) : (
                  m.chat_writing({ name: present[0].name })
                )
              ) : (
                <span className="block py-1.5 text-muted-foreground empty:hidden">{status}</span>
              )}
            </output>
            {since && present[0] && !told && (
              <span className="label py-1.5">
                <Elapsed from={timestampMs(since)} />
              </span>
            )}
          </div>
          {trouble}
          <Waits conversation={id} name={(one) => who(one).name} far={apart} />
          {children}
        </div>
      </footer>
    </div>
  )
}

const narrow = "max-w-190"

/** Why somebody does not answer. */
export function Trouble({ of }: { of: { id: string; name?: string; problem: ModelProblem }[] }) {
  const [busy, setBusy] = useState(false)
  const agents = useAgents()
  if (of.length === 0) return null
  // Another model for one of them is chosen on its page, if it is not one of the
  // default ones that is of no use.
  const own = of.flatMap(({ id, problem }) =>
    isAboutModel(problem) ? (agents?.filter((a) => a.id === id && a.chat) ?? []) : [],
  )
  // What is up with a provider, whatever the model, is seen to where it is connected.
  const theirs = of.find(({ problem }) => problem.provider && !isAboutModel(problem))?.problem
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
        <p className="remark text-muted-foreground">{m.first_tries_again()}</p>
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
            {...(theirs
              ? { to: "/admin/providers", search: mending(theirs.provider, theirs.kind).search }
              : { to: "/admin/models" })}
            className={cn(buttonVariants({ variant: "ghost" }), "max-md:h-11")}
          >
            {theirs ? m.providers_title() : m.models_title()}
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

function Said({
  id,
  name,
  unread,
  who,
  working,
  room,
  nudge,
  between,
  group,
  agent = "",
  work,
  live,
  turning,
  moved,
  answer,
  quotes,
}: {
  id: string
  name: string
  unread: number
  who(id: string): Person
  /** The agents that are at work. */
  working: readonly Person[]
  room: boolean
  nudge?: Nudges
  between?: Between
  group?: { several: boolean }
  /** What the agent whose light it is is called: it alone is there where somebody can
   * forward its words to it. */
  agent?: string
  work?: Work
  live(id: string): RefObject<HTMLSpanElement | null>
  /** The portrait beside the turn that runs. */
  turning: RefObject<HTMLSpanElement | null>
  moved(): void
  answer?(line: Line): void
  quotes(line: Line, passage: string): void
}) {
  const talk = useTalk(id)
  const sent = useOutbox(id)
  const reactions = useReactions()
  const kept = useKept(id, working.map((one) => one.id).join())
  const known = lines(useAsked(talk?.events ?? []), sent)
  // The words wait for the work that led to them, or they would move when it
  // comes.
  const worked = !work || (!!work.turns && !behind(talk?.events[0]?.id, work.turns))
  const { opened: isOpen, from, waits } = useUnread(id, known, unread, !!talk && worked, talk?.more)
  const said = isOpen ? known : []
  const rows = weave(said, !!talk?.more, work?.turns ?? { turns: [], more: false })
  const begun = days(rows)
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
  const marked = useSought(id, all, body, talk?.events[0]?.id, talk?.more, leave)
  // A turn belongs to the words it ended with.
  const below = rows.findIndex(
    ({ line }) => from !== undefined && !!line?.event && line.event.id >= from,
  )
  const over = beside(rows, below, -1)
  const cut = over?.turn && turnOf(rows[below]!.line!) === over.turn.id ? rows.indexOf(over) : below

  // The light of each stands beside the words they said, if those are the last, or where
  // the next ones will come.
  const words = useWords()
  const last = all.at(-1)
  const spoke = last?.text !== undefined && working.some((one) => one.id === last.by)
  const lit = spoke ? all.findLastIndex((l) => !l.follows) : -1
  const silent = working.filter((one) => !spoke || one.id !== last.by)

  /** The last portrait of each, which the Tab key stops at. */
  const reached = new Map<string, string>()
  for (const { line, turn } of nudge ? rows : [])
    if (turn) reached.set(work!.by(turn).id, turn.id)
    else if (line && !line.own && !line.follows && line.text !== undefined)
      reached.set(line.by, line.key)
  const face = (one: Person, key: string, className?: string) =>
    nudge?.near.includes(one.id) && (
      <Nudge
        who={one}
        nudge={nudge.nudge}
        reached={reached.get(one.id) === key}
        className={className}
      />
    )

  /** What the user can do with a message. Where others are than the user and agents, the
   * user is not one of them, and only sees what they put on it. An exchange is one with an
   * agent: neither the user nor a coding agent has any. */
  function doable(line: Line): Doable {
    const event = line.event!.id
    const keeps = !line.own && !turnOf(line) && nameOf(line.by) !== undefined
    return {
      sides: reactions(event).sides,
      react:
        answer && !between && !group
          ? (emoji, on, picture) => react(id, event, emoji, on, picture)
          : undefined,
      answer: answer && (() => answer(line)),
      quote: answer && ((passage) => quotes(line, passage)),
      text: untagged(line.text ?? "", line.emoji),
      kept: kept.has(event),
      keep: keeps ? (on) => kept.set(event, on) : undefined,
    }
  }

  /** What is on a message, and the buttons for what can be done with it. */
  function partsOf(line: Line) {
    const event = line.event!.id
    const { failed } = reactions(event)
    const { sides, react: reacts, keep } = doable(line)
    const lost = kept.failed(event)
    return {
      actions: (answer || keep) && (
        <>
          {/* It may be there alone, and then stands beside the date. */}
          {keep && <Keep kept={kept.has(event)} stays={line.last} set={keep} />}
          {answer && <Answer to={() => answer(line)} />}
          {reacts && <ReactButton conversationId={id} sides={sides} react={reacts} />}
        </>
      ),
      below: (sides.length > 0 || failed || lost) && (
        <Reactions sides={sides} failed={failed || lost} who={who} react={reacts} />
      ),
    }
  }

  const isMarked = ({ line }: (typeof rows)[number]) =>
    !!line?.event && (marked === String(line.event.id) || kept.isNew(line.event.id))
  const some = rows.some(isMarked)
  /** Whether a row is marked: a message by itself, and what stands between two such messages,
   * as the line of a turn does, with them. */
  const isLit = (at: number) => {
    if (!some) return false
    if (rows[at]?.line?.text !== undefined) return isMarked(rows[at])
    const before = rows.slice(0, at).findLast((row) => row.line?.text !== undefined)
    const after = rows.slice(at + 1).find((row) => row.line?.text !== undefined)
    return !!before && !!after && isMarked(before) && isMarked(after)
  }
  /** Marked rows one after another are one piece. */
  const markOf = (at: number) =>
    isLit(at) ? cn(mark, at + 1 !== cut && isLit(at + 1) && marksOn) : undefined

  function drawn({ line, turn, compaction }: (typeof rows)[number], at: number) {
    if (compaction)
      return (
        <div key={compaction.id} className={cn("min-w-0", marks, markOf(at))}>
          {work!.compacted(compaction)}
        </div>
      )
    if (turn) {
      const running = turn.state === CodingState.RUNNING
      const end = beside(rows, at, 1)?.line
      const to = end && turnOf(end) === turn.id ? names(end, who) : undefined
      return (
        <div key={turn.id} className={cn("min-w-0", marks, markOf(at))}>
          {work!.draw(
            turn,
            running ? turning : undefined,
            to,
            // In the middle of its line.
            face(work!.by(turn), turn.id, "top-0 pointer-coarse:top-0"),
          )}
          {running && <LiveTurnReply turnId={turn.id} who={work!.by(turn)} room={room} />}
        </div>
      )
    }
    const above = beside(rows, at, -1)?.turn
    const i = all.indexOf(line)
    const asked = line.event?.body
    if (asked?.case === "secret")
      return (
        <Secret
          key={line.key}
          of={asked.value}
          name={who(line.by).name}
          // It belongs to the words above it.
          className={cn(rows[at - 1]?.line?.by === line.by && "-mt-2.5", (!work || room) && "pl-8")}
        />
      )
    // Several such lines in a row belong together.
    if (line.text === undefined)
      return (
        <div
          key={line.key}
          className={cn(i > 0 && all[i - 1]!.text === undefined && "-mt-3", marks, markOf(at))}
        >
          <Happened
            line={line}
            who={who}
            work={work && !room}
            alone={work || room ? undefined : name}
            between={between}
            group={!!group}
          />
        </div>
      )
    const parts = line.event && partsOf(line)
    if (above && turnOf(line) === above.id)
      return (
        <article
          key={line.key}
          aria-label={words.messageFrom(who(line.by).name)}
          data-event={line.event!.id}
          data-news={newsOf(line)}
          tabIndex={-1}
          // Close to the line of the turn that led to it, and among
          // others under the name in that.
          className={cn("relative -mt-2 outline-none", marks, markOf(at))}
        >
          <div className={cn("lt-message-line", room && "pl-8")}>
            <div className="min-w-0 flex-auto">
              <Article>{line.text}</Article>
              {parts?.below && <div className="lt-message-reactions">{parts.below}</div>}
            </div>
            {parts?.actions && (
              <div
                className={cn(
                  "lt-message-actions lt-message-actions--apart",
                  room ? "left-8" : "left-0",
                )}
              >
                {parts.actions}
              </div>
            )}
          </div>
        </article>
      )
    const follows = line.follows && !above && at !== cut
    return (
      <Row
        key={line.key}
        line={{
          ...line,
          follows,
          reply:
            line.reply &&
            pictured(
              line.reply,
              talk?.events.find((e) => String(e.id) === line.reply!.event),
            ),
        }}
        face={!line.own && !follows && face(who(line.by), line.key)}
        who={who}
        room={room || !!work}
        among={between ? "external" : group && "group"}
        several={group?.several}
        agent={agent}
        live={i === lit ? live(line.by) : undefined}
        {...parts}
        className={markOf(at)}
        seek={(event) => sought.set({ conversation: id, event })}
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
        className="h-full overflow-x-hidden overflow-y-auto px-6 pt-7 pb-6 [overflow-anchor:none] [scrollbar-gutter:stable_both-edges] max-md:px-3.5 max-md:pt-5"
      >
        {/* oxlint-disable-next-line jsx-a11y/click-events-have-key-events -- it only hears of what the buttons within do, with keys too */}
        <MessageMenu
          conversationId={id}
          of={(event) => {
            const line = all.find((l) => String(l.event?.id) === event)
            return line && doable(line)
          }}
          ref={body}
          role="log"
          aria-label={name}
          onClickCapture={opened}
          className={cn(
            "relative mx-auto grid min-h-full grid-cols-[minmax(0,1fr)] content-end gap-5",
            narrow,
          )}
        >
          {talk?.more && state === "failed" && (
            <p className="label text-center text-muted-foreground">{m.chat_older_failed()}</p>
          )}
          {rows.flatMap((row, i) => {
            const day = begun.get(i)
            return [
              ...(day === undefined ? [] : [<Day key={`day:${dayOf(day)}`} at={day} />]),
              ...(i === cut ? [<FromHere key="new" />] : []),
              drawn(row, i),
            ]
          })}
          {silent.map((one) => (
            <Message key={one.id} from={portraitOf(one)} unnamed={!room} portraitRef={live(one.id)}>
              {/* Its line, so that the page does not move when the words come. */}
              <p aria-hidden>{"\u00a0"}</p>
            </Message>
          ))}
        </MessageMenu>
      </div>
      {answer && (
        <QuoteSelected
          of={(event) => {
            const line = all.find((l) => String(l.event?.id) === event)
            return line && doable(line).quote
          }}
        />
      )}
      {far && (
        <Button
          variant="outline"
          // By night an outlined button lets through what is behind it, unless told not to.
          className="absolute bottom-3 left-1/2 -translate-x-1/2 bg-card shadow-md max-md:h-11 dark:bg-card dark:hover:bg-muted"
          onClick={() => down("smooth")}
        >
          <ArrowDown />
          {m.chat_newest()}
        </Button>
      )}
    </div>
  )
}

/** The words a coding agent is streaming right now for a running turn, placed
 * where the finished reply will land. */
function LiveTurnReply({ turnId, who, room }: { turnId: string; who: Person; room: boolean }) {
  const words = useWords()
  const reply = useLiveTurn(turnId).findLast(
    (it) => !it.parent && !it.settling && it.kind === LiveKind.REPLY && it.text.trim() !== "",
  )
  if (!reply) return null
  return (
    <article aria-label={words.messageFrom(who.name)} className="relative mt-3 outline-none">
      <div className={cn("lt-message-line", room && "pl-8")}>
        <div className="min-w-0 flex-auto">
          <Article>{reply.text}</Article>
        </div>
      </div>
    </article>
  )
}

/** Where an agent took what it told itself, or brought it from. A place other than its
 * main conversation is named, and one gets there by its name. */
function Passed({
  of: { toMain, other, out },
  name,
  agentId,
}: {
  of: Pass
  name: string
  agentId: string
}) {
  if (!other) return toMain ? m.room_passed_on({ name }) : m.room_passed_in({ name })
  // Where it stands in the sentence is for each language to say.
  const [to, from] = other.private
    ? [m.private_passed_to, m.private_passed_from]
    : other.group
      ? [m.group_passed_to, m.group_passed_from]
      : [m.room_passed_to, m.room_passed_from]
  const [before, after] = (out ? to : from)({ name, topic: "\u0000" }).split("\u0000")
  return (
    <>
      {before}
      <PlaceLink
        agentId={agentId}
        id={other.id}
        of={other}
        className="text-primary underline underline-offset-3"
      >
        {other.group ? groupName({ name: other.topic }) : other.topic}
      </PlaceLink>
      {after}
    </>
  )
}

/** The next row on one side that is not about something the user is asked to enter. That
 * comes between a turn and the words it ended with. */
function beside(rows: Woven[], at: number, step: 1 | -1) {
  let i = at + step
  while (rows[i]?.line?.event?.body.case === "secret") i += step
  return rows[i]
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

/** Stands over the first thing of a day. */
const Day = ({ at }: { at: number }) => (
  <p className="label text-center text-muted-foreground">{dayNamed(at)}</p>
)

/** Something nobody said: who came and went, what the room is about now or an
 * agent is called, whom the user has paused or had go on, has parted from or met
 * again or nudged, when an agent wakes by itself, which model answers it from here on, and
 * what one took from here to its own conversation or the other way. In the main one also
 * that the user brought it into a group. */
function Happened({
  line: { event, by },
  who,
  work,
  alone,
  between,
  group,
}: {
  line: Line
  who(id: string): Person
  /** Only a coding agent is there. */
  work?: boolean
  /** The one whose main conversation it is. */
  alone?: string
  between?: Between
  group: boolean
}) {
  const body = event!.body
  if (body.case === "pass")
    return (
      <div className="grid gap-1 pl-8 text-muted-foreground">
        <p className="label wrap-anywhere">
          <Passed of={body.value} name={who(by).name} agentId={by} />
        </p>
        <p className="ui border-l-2 pl-3 wrap-anywhere whitespace-pre-wrap">{body.value.text}</p>
      </div>
    )
  if (body.case === "invited") return <Invited of={body.value} by={event!} name={alone ?? ""} />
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
        if (by && by === body.value) return m.room_came({ name: who(by).name })
        return by
          ? m.room_joined_by({ name: who(body.value).name, by: who(by).name })
          : m.room_joined({ name: who(body.value).name })
      case "removed":
        return by
          ? m.room_removed_by({ name: who(body.value).name, by: who(by).name })
          : m.room_removed({ name: who(body.value).name })
      case "renamed":
        return m.room_renamed({ topic: body.value })
      case "replaced":
        return <InPlace of={body.value} />
      case "nudged":
        return m.room_nudged({ name: who(body.value).name })
      case "stopped":
        if (by) return m.room_was_stopped_by({ name: who(by).name })
        return work
          ? m.coding_was_stopped()
          : between
            ? m.contact_was_stopped({ name: between.agent.name })
            : alone
              ? m.contact_was_stopped({ name: alone })
              : group
                ? m.group_was_stopped()
                : m.room_was_stopped()
      case "blocked":
        return m.contact_was_blocked({ name: between?.external.name ?? "" })
      default:
        return null
    }
  }
}

/** That the user brought an agent into a group, and the way there. It waits until they
 * have decided. */
function Invited({
  of: { groupId, name: called },
  by: { conversationId },
  name,
}: {
  of: InvitedTo
  by: Pick<Event, "conversationId">
  /** The agent. */
  name: string
}) {
  const agentId = useAgents()?.find((a) => a.mainConversationId === conversationId)?.id
  const here = useGroups(agentId ?? "", !!agentId)
    .data?.groups.find((g) => g.id === groupId)
    ?.agents.find((a) => a.agentId === agentId)
  const waits = here && standingIn(here) === "undecided"
  const group = groupName({ name: called })
  return (
    <div className="flex flex-wrap items-center gap-x-3 gap-y-1.5 pl-8">
      <p className="label wrap-anywhere text-muted-foreground">
        {(waits ? m.group_invited_waits : m.group_invited)({ name, group })}
      </p>
      {agentId && (
        <Link
          to="/agents/$agentId/groups/$groupId"
          params={{ agentId, groupId }}
          aria-label={m.group_view_named({ group })}
          className={cn(buttonVariants({ variant: "outline", size: "sm" }), "max-md:h-11")}
        >
          {m.group_view()}
        </Link>
      )}
    </div>
  )
}

/** Which model answers from here on, and why not the first one. */
function InPlace({ of: { model, problem, by, byProvider } }: { of: Replaced }) {
  const provider = problem?.provider ?? ""
  const called = useNamed({ of: [provider, byProvider] })
  return m.model_replaced({
    model: plain(called({ provider, model }).label),
    why: problem ? briefly(problem.kind) : m.why_failed(),
    now: plain(called({ provider: byProvider, model: by }).label),
  })
}

/** How it looks when one has just gone to it from a reply, or kept what it belongs to. */
const marks = `transition-[background-color,box-shadow] duration-160 ${held}`
/** It reaches 8px over what it marks on all sides, and moves nothing by that. Closer to each
 * other than this no two messages are. */
const mark = "bg-accent shadow-[0_0_0_8px_var(--accent)]"
/** The same over all the space to the next one, which lies over whatever of it is too much. */
const marksOn = "shadow-[0_0_0_8px_var(--accent),0_12px_0_8px_var(--accent)]"

/** Has the next words be a reply to a message, beside that. */
const Answer = ({ to }: { to(): void }) => (
  <Button
    variant="ghost"
    size="icon-xs"
    aria-label={m.reply()}
    // What was said is read out as it comes, and this is no part of it.
    aria-live="off"
    className="text-muted-foreground [&_svg]:size-3.5!"
    onClick={to}
  >
    <Reply />
  </Button>
)

/** A sticker alone stands for itself, without the ground that words of the user's have. */
const isBare = ({ text, files, quote, reply, lacks }: Line) =>
  !text && !quote && !reply && lacks.length === 0 && files.every((f) => f.sticker)

/** Whom a message is for, as it is written to the user. That it is for them alone goes
 * without saying: it stands over nearly every one, and hides the few for somebody else. */
function names({ to, toAll, toUser }: Line, who: (id: string) => Person) {
  if (toAll) return [m.room_everyone(), ...to.map((id) => who(id).name)]
  return to.length > 0 && toUser
    ? [...to.map((id) => who(id).name), m.room_you()]
    : to.map((id) => who(id).name)
}

function Row({
  line,
  face,
  who,
  room,
  among,
  timeOf: timed = timeOf,
  several = false,
  agent,
  live,
  undelivered,
  className,
  actions,
  below,
  seek,
}: {
  line: Line
  /** What lies over the portrait. */
  face?: ReactNode
  who(id: string): Person
  room: boolean
  among?: Among
  /** How its time is written. By itself where a line above says which day it is. */
  timeOf?(at: number): string
  /** Whether a group ever had several agents. */
  several?: boolean
  agent: string
  live?: RefObject<HTMLSpanElement | null>
  /** It is not on the platform it was for. */
  undelivered?: Undelivered[]
  className?: string
  /** What the user can do with it. */
  actions?: ReactNode
  /** What was put on it. */
  below?: ReactNode
  /** Goes to the message with an event. */
  seek?(event: string): void
}) {
  const { own, sent, event, follows, reply } = line
  const state = sent && (sent.failed ? "failed" : "sending")
  // Words that name somebody say themselves whom they are for.
  const says = own && named(line.text ?? "", line.to.map(who))
  // So does what they answer.
  const answers = own && line.to.length === 1 && line.to[0] === reply?.who
  // And in a group agents whisper to the user alone, who has nobody else to whisper to
  // where there is one agent.
  const plainly = among === "group" && (own ? !several : line.whisper)
  const to =
    answers || plainly || (says && (says.all || says.to.length > 0)) ? [] : names(line, who)
  const spoken = isSpoken(line.files)
  const origin = originOf(line)
  const edited = isEdited(line)
  // With a name over it, the time stands beside that. That it was edited belongs
  // to one message, and stands there wherever that is in a run.
  const dated = line.last || (room && !follows) || edited
  return (
    <div
      data-event={event?.id}
      data-news={newsOf(line)}
      tabIndex={-1}
      className={cn("relative outline-none", follows && "-mt-3", marks, className)}
    >
      <Message
        {...(own
          ? {}
          : { from: portraitOf(who(line.by)), follows, unnamed: !room, portraitRef: live })}
        to={to.length > 0 ? to : undefined}
        whisper={line.whisper || (own && (among === "external" || (among === "group" && !!sent)))}
        date={
          dated
            ? [edited && m.message_edited(), timed(line.at)].filter(Boolean).join(" · ")
            : undefined
        }
        // The page of a group says itself which platform it is on.
        via={among === "group" ? topicOf(line) : platformName(viaOf(line))}
        state={state}
        bare={isBare(line)}
        actions={actions}
        reactions={below}
      >
        {origin && (
          <p className="caption wrap-anywhere text-muted-foreground">{forwarded(origin, agent)}</p>
        )}
        {reply && (
          <Replied
            of={reply}
            by={saidBy(reply, who)}
            agent={agent}
            go={reply.event && seek ? () => seek(reply.event) : undefined}
            className="my-1"
          />
        )}
        {line.quote && <Quoted of={line.quote} className="my-1" />}
        {/* What was spoken stands below the recording of it. */}
        {spoken && <Files files={line.files} />}
        {event?.body.case === "letter" ? (
          <Written letter={event.body.value} at={line.at} zone={event.timeZone} small />
        ) : own || who(line.by).external ? (
          // What somebody typed is what one sees. Agents write Markdown.
          line.text && <Words line={line} />
        ) : (
          // A coding agent has no custom emoji, and may write of what looks like one.
          line.text && (
            <Article emoji={turnOf(line) ? undefined : line.emoji} cards>
              {line.text}
            </Article>
          )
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
          among={among}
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

/** What somebody typed, as it is. In the user's words a quote is paler, code is set as such and
 * the names of those who hear it stand out, and what does not fit on a line of a quote or of a
 * list goes on below its text and not below its sign. */
function Words({ line }: { line: Line }) {
  const { own, sent, text = "", emoji } = line
  if (!own)
    return (
      <p className="whitespace-pre-wrap">
        <Typed text={text} emoji={emoji} />
      </p>
    )
  const called = placed(text, line.marks)
  return (
    <p className="whitespace-pre-wrap">
      {signed(text).map((block) =>
        block.code ? (
          <code key={block.at} className="code my-1 block bg-muted px-3 py-2">
            {block.text}
          </code>
        ) : (
          <span
            key={block.at}
            className={cn("block", block.quoted && "text-muted-foreground")}
            style={block.sign ? { paddingLeft: widthOf(block.sign) } : undefined}
          >
            {block.sign && (
              <span
                className="inline-block"
                style={{ minWidth: widthOf(block.sign), marginLeft: `-${widthOf(block.sign)}` }}
              >
                {block.sign}
              </span>
            )}
            {pieces(block, called).map((one, i) =>
              one.is === "code" ? (
                // oxlint-disable-next-line react/no-array-index-key -- they never change places
                <code key={i} className="code bg-muted box-decoration-clone px-1 py-0.5">
                  {one.text}
                </code>
              ) : one.is === "file" ? (
                // oxlint-disable-next-line react/no-array-index-key -- as above
                <PlaceName key={i} place={one.file!}>
                  {one.text}
                </PlaceName>
              ) : one.is === "name" ? (
                // oxlint-disable-next-line react/no-array-index-key -- as above
                <strong key={i}>{one.text}</strong>
              ) : sent ? (
                one.text
              ) : (
                // oxlint-disable-next-line react/no-array-index-key -- as above
                <Typed key={i} text={one.text} emoji={emoji} />
              ),
            )}
            {/* An empty line at the end is seen, and copied, only with another behind it. */}
            {(block.text.endsWith("\n") || !(block.sign || block.text)) && "\n"}
          </span>
        ),
      )}
    </p>
  )
}

/** About how wide the sign before a line is, in the type of what is said. */
const widthOf = (sign: string) =>
  `${[...sign].reduce((all, c) => all + (widths[c] ?? (/\s/.test(c) ? 0.25 : 0.55)), 0)}em`
const widths: Record<string, number> = { ">": 0.68, ".": 0.25, ")": 0.35 }

/** Some of what was said with an agent, to be read somewhere else. */
export function Excerpt({
  events,
  who,
  place,
  agent,
}: {
  events: Event[]
  who(id: string): Person
  /** Where that was; without it, it was the agent's main conversation. */
  place?: Place
  agent: string
}) {
  const among = place?.private ? "external" : place?.group ? "group" : undefined
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-5">
      {lines(events, []).map((line) =>
        line.text === undefined ? (
          <Happened key={line.key} line={line} who={who} group={!!place?.group} />
        ) : (
          <Row
            key={line.key}
            line={line}
            who={who}
            room={!!place}
            timeOf={when}
            among={among}
            agent={agent}
          />
        ),
      )}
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
  [Reason.ORIGINAL]: m.im_lost_original,
  [Reason.NEEDS]: m.im_lost_needs,
  [Reason.NO_VOICE]: m.im_lost_no_voice,
}

/** What is another matter where it was not for the user. */
const lostAmong: Record<Among, Partial<typeof lost>> = {
  external: { [Reason.BLOCKED]: m.im_lost_blocked_external },
  group: { [Reason.BLOCKED]: m.im_lost_blocked_group, [Reason.SHUT]: m.im_lost_shut_group },
}

/** Why something an agent said is not where it was sent. Most is on its way for
 * no longer than a moment, and nothing is said about that. Files are named, and
 * those that did not arrive for one reason together. */
function NotThere({
  all,
  agent,
  platform,
  at,
  among,
}: {
  all: Undelivered[]
  agent: string
  platform: string
  at: number
  /** It was for others than the user. */
  among?: Among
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
              {((among && lostAmong[among][together[0]!.reason]) ?? lost[together[0]!.reason])?.({
                platform,
                agent,
              })}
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

/** Goes to the message that is sought, and as far back as it takes. It returns the
 * event of one that was just found, for as long as that is marked. */
function useSought(
  id: string,
  all: Line[],
  body: RefObject<HTMLElement | null>,
  first: bigint | undefined,
  more: boolean | undefined,
  leave: () => void,
) {
  const want = sought.use()
  const { event, found = false } = want?.conversation === id ? want : {}
  const there = event !== undefined && all.some((line) => String(line.event?.id) === event)
  useEffect(() => {
    if (event === undefined || found || first === undefined) return
    if (there) {
      leave()
      const row = body.current!.querySelector<HTMLElement>(`[data-event="${event}"]`)
      row?.scrollIntoView({ block: "center" })
      row?.focus({ preventScroll: true })
      sought.set({ conversation: id, event, found: true })
    } else if (more && first > BigInt(event)) {
      leave()
      older(id).catch(() => sought.set(undefined))
    } else sought.set(undefined)
  }, [id, event, found, there, first, more, body, leave])
  useEffect(() => {
    if (!found) return
    const over = setTimeout(() => sought.set(undefined), 1_500)
    return () => clearTimeout(over)
  }, [found])
  return found ? event : undefined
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
  // What else the user did there, such as renaming the room, is nothing to go down for.
  const said = last?.own && last.text !== undefined ? last.key : undefined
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
    // What opens over the page moves nothing in it.
    const opens = "[aria-expanded=false]:not([aria-haspopup]), summary"
    if ((target as Element).closest(opens)) stick.current = false
  }
  return { box, body, far, down, scrolled, opened, leave, state }
}
