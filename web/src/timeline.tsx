import { Seal } from "@letterati/react"
import { Link } from "@tanstack/react-router"
import { cn } from "cn"
import { ChevronRight } from "lucide-react"
import { createContext, Fragment, type ReactNode, use, useState } from "react"

import { CacheUse } from "@/cache-use"
import { Block } from "@/code"
import { Facts } from "@/facts"
import { Code } from "@/coloured"
import { span } from "@/elapsed"
import { Files } from "@/files"
import { isSpoken, keptOf } from "@/lib/files"
import { platformName } from "@/lib/im"
import { forwarded, lacking } from "@/lib/lines"
import { locale } from "@/lib/look"
import { briefly, providerName, useModels, written } from "@/lib/models"
import { beside, brief, headed } from "@/lib/head"
import { plain } from "@/lib/plain"
import { portraitOf } from "@/lib/portrait"
import { languageOf } from "@/lib/script"
import { type Stuck, uncut } from "@/lib/stickers"
import { answered, at, byProgram, given, type Told, useWhole } from "@/lib/timeline"
import { when } from "@/lib/when"
import { Card, pressable } from "@/page"
import { m } from "@/paraglide/messages"
import type { Agent } from "@rpc/letterati/v1/agents_pb"
import {
  type Argument,
  CacheUse_State,
  type AbsentModel,
  type ModelCall,
  Occasion,
  type Passage,
  type TimelineCall,
  type TimelineEntry,
  type TimelineHeard,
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

/** Whose timeline it is, for all that stands below. */
export const Whose = createContext<Agent>(undefined!)

/** The wake that stands around it. */
export const Around = createContext<Wake>(undefined!)

/** What the programs of a wake called. */
export const Programs = createContext<ReturnType<typeof byProgram>>(new Map())

/** It has a place to itself: all of a text is read at once, and nothing in it is folded or
 * scrolls by itself. */
export const Entire = createContext(false)

/** The day of a wake stands over it, and is not said again with every step. */
export function Time({ of }: { of: TimelineEntry }) {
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

/** All that an agent did in one exchange, the first wake first, for whoever looks at that
 * somewhere else. */
export function Steps({ agent, wakes }: { agent: Agent; wakes: Told[] }) {
  // The providers' names are read by those who write them.
  useModels()
  return (
    <Whose value={agent}>
      <div className="grid grid-cols-[minmax(0,1fr)] gap-6">
        {wakes.map((told) => (
          <WakeCard key={told.wake.id} told={told} />
        ))}
      </div>
    </Whose>
  )
}

export const link =
  "text-primary underline decoration-border underline-offset-3 wrap-anywhere hover:decoration-current max-md:-my-3 max-md:inline-block max-md:py-3"

/** How a wake stands, unless it is simply over. */
export const stateOf = (state: WakeState) =>
  ({
    [WakeState.GOING as number]: m.timeline_going(),
    [WakeState.WAITING]: m.timeline_waiting(),
    [WakeState.STOPPED]: m.timeline_stopped(),
  })[state]

function WakeCard({ told: { wake, entries } }: { told: Told }) {
  const title = why(wake.why, wake.by)
  const word = stateOf(wake.state)
  const programs = byProgram(entries)
  const within = new Set([...programs.values()].flat())
  return (
    <section aria-label={title} className="grid grid-cols-[minmax(0,1fr)] gap-2.5">
      <header className="flex flex-wrap items-baseline gap-x-3 gap-y-0.5">
        <h2 className="ui-strong wrap-anywhere">{title}</h2>
        <p className="label flex min-w-0 flex-wrap gap-x-3 text-muted-foreground tabular-nums">
          <span>{when(at(wake))}</span>
          <span>{m.turn_steps({ count: wake.steps })}</span>
          {word && <span>{word}</span>}
        </p>
      </header>
      <Card>
        <Around value={wake}>
          <Programs value={programs}>
            <div className="grid grid-cols-[minmax(0,1fr)] py-1.5">
              {entries
                .filter((entry) => !within.has(entry))
                .map((entry) => (
                  <Entry key={entry.id} entry={entry} all={entries} />
                ))}
            </div>
          </Programs>
        </Around>
      </Card>
    </section>
  )
}

/** What woke an agent, or what it heard, in a word. */
export function why(what: Occasion, by: string) {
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
    case Occasion.SECRET:
      return m.timeline_why_secret()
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

function Entry({ entry, all: others }: { entry: TimelineEntry; all: TimelineEntry[] }) {
  const { body } = entry
  switch (body.case) {
    case "heard":
      return <Heard entry={entry} of={body.value} />
    case "step":
      return <Step entry={entry} of={body.value} all={others} />
    case "call":
      return <Call id={entry.id} call={body.value} />
    case "said":
      return <Said entry={entry} of={body.value} />
    case "note":
      return (
        <Aside label={m.timeline_note()} text={body.value} id={entry.id}>
          {pickNote}
        </Aside>
      )
    case "summary":
      return (
        <>
          {body.value.model && <Cost of={body.value.model} entry={entry} />}
          <Aside label={m.timeline_summary()} text={body.value.text} id={entry.id}>
            {pickSummary}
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

export const pickHeard: Pick = ({ body }) => (body.case === "heard" ? body.value.text : undefined)
export const pickNote: Pick = ({ body }) => (body.case === "note" ? body.value : undefined)
export const pickSummary: Pick = ({ body }) =>
  body.case === "summary" ? body.value.text : undefined

/** Whether these are somebody's words, and not what Letterati told of something. */
export const isWritten = ({ what }: TimelineHeard) =>
  what === Occasion.MESSAGE || what === Occasion.LETTER

/** What somebody wrote stands there. What the core told is for the agent, and long:
 * it is folded, and needs no name where the wake has it already. */
function Heard({ entry, of }: Shown<TimelineHeard>) {
  const { what, by, text } = of
  const { why: title } = use(Around)
  if (!isWritten(of))
    return (
      <Aside label={what === title ? m.timeline_note() : why(what, by)} text={text} id={entry.id}>
        {pickHeard}
      </Aside>
    )
  return (
    <div className={cn(row, "py-1.5")}>
      <div className="col-start-2 grid grid-cols-[minmax(0,1fr)] gap-0.5">
        <Wrote entry={entry} of={of} />
      </div>
    </div>
  )
}

/** What somebody wrote to the agent, with all that belongs to it. */
export function Wrote({ entry, of }: Shown<TimelineHeard>) {
  const { by, text, emoji, files, via, whisper, quote, forwardedFrom, replyTo } = of
  const { name } = use(Whose)
  const kept = files.map(keptOf)
  const spoken = isSpoken(kept)
  return (
    <>
      <p className="label flex flex-wrap gap-x-3 text-muted-foreground">
        <span className="wrap-anywhere">{by || m.timeline_you()}</span>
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
    </>
  )
}

/** The message that one is a reply to, with the name the timeline has for whoever said
 * it. */
function Answers({ of, agent }: { of: Reply; agent: string }) {
  const reply = toldReply(of)
  return <Replied of={reply} by={saidBy(reply, () => of)} agent={agent} className="my-1" />
}

export function Said({
  entry,
  of: { text, emoji, files, via, whisper, replyTo },
  className = cn(row, "py-1.5"),
}: Shown<TimelineSaid> & { className?: string }) {
  const whose = use(Whose)
  const { name } = whose
  const kept = files.map(keptOf)
  const spoken = isSpoken(kept)
  return (
    <div className={className}>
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
export const took = (ms: number) =>
  ms < 10_000
    ? m.timeline_seconds({ seconds: Math.max(0.1, Math.round(ms / 100) / 10) })
    : span(Math.round(ms / 1000))

const count = (tokens?: bigint) => (tokens === undefined ? "—" : written(Number(tokens)))

/** The model that should have answered, and why it did not. */
export const Instead = ({ of }: { of?: AbsentModel }) =>
  !!of?.model && (
    <span className="wrap-anywhere">
      {m.timeline_instead({
        model: `${providerName(of.provider)} · ${plain(of.model)}`,
        why: briefly(of.why),
      })}
    </span>
  )

/** The way to the context that a model was called in. */
export function InContext({ of: { context }, step }: { of: ModelCall; step: bigint }) {
  const { id: agentId } = use(Whose)
  if (!context) return null
  return (
    <Link
      to="/admin/agents/$agentId/contexts/$contextId"
      params={{ agentId, contextId: context.id }}
      search={{ step: Number(step) }}
      className={link}
    >
      {context.position
        ? m.timeline_context({ number: context.number, position: context.position })
        : m.timeline_context_end({ number: context.number })}
    </Link>
  )
}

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
  const { for: absent, cache } = of
  return (
    <p
      className={cn(
        "caption mx-4.5 mt-1.5 flex flex-wrap gap-x-3 border-t pt-2.5 pb-1 text-muted-foreground tabular-nums first:mt-0 first:border-t-0 first:pt-1.5",
      )}
    >
      <span className="wrap-anywhere">
        {providerName(provider)} · {plain(model)}
        {effort && ` · ${plain(effort)}`}
      </span>
      <Instead of={absent} />
      <Time of={entry} />
      <span>{m.timeline_took({ time: tookMs > 0 ? took(Number(tookMs)) : "—" })}</span>
      <span>{m.timeline_input({ count: count(inputTokens) })}</span>
      <span>{m.timeline_cached({ count: count(cachedTokens) })}</span>
      <span>{m.timeline_output({ count: count(outputTokens) })}</span>
      <InContext of={of} step={entry.id} />
      {cache && cache.state !== CacheUse_State.FIRST && <CacheUse of={of} alone />}
      {children}
    </p>
  )
}

function Step({ entry, of, all: others }: Shown<TimelineStep> & { all: TimelineEntry[] }) {
  const { model, cut, sealed, reasoning, text } = of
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
          {pickReasoning}
        </Aside>
      )}
      {text && !summed && (
        <Aside label={m.timeline_thought()} text={text} id={entry.id}>
          {pickThought}
        </Aside>
      )}
      {waiting(use(Around), entry.id, of, others).map(({ call, state }) => (
        <Call key={call.id} id={entry.id} call={call} state={state} />
      ))}
    </>
  )
}

export const pickReasoning: Pick = ({ body }) =>
  body.case === "step" ? body.value.reasoning : undefined
export const pickThought: Pick = ({ body }) => (body.case === "step" ? body.value.text : undefined)

/** The calls of a step that nothing came back of, and how each stands. Only a step that goes
 * on now has one that runs. */
export const waiting = (
  { state }: Wake,
  id: bigint,
  { open }: TimelineStep,
  entries: TimelineEntry[],
) => {
  const done = answered(entries, id)
  return open
    .filter((call) => !done.has(call.id))
    .map((call, i) => ({
      call,
      state:
        state !== WakeState.GOING
          ? m.timeline_no_result()
          : i === 0
            ? m.timeline_running()
            : m.timeline_queued(),
    }))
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
    <div>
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

export type Pick = (entry: TimelineEntry) => Passage | undefined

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
  const { name } = call
  const made = use(Programs).get(call) ?? []
  return (
    <Opens
      label={<code className="code">{plain(name)}</code>}
      shows={plain(given(call)).slice(0, 200)}
      end={
        (made.length > 0 || call.failed || call.held || state) && (
          <Became made={made} of={call} state={state} />
        )
      }
    >
      <Did id={id} call={call} />
    </Opens>
  )
}

/** What became of a call, in a word or two. */
export function Became({
  made,
  of,
  state,
}: {
  /** What a program that it ran called. */
  made: TimelineEntry[]
  of: TimelineCall
  state?: string
}) {
  const lost = made.filter(({ body }) => body.case === "call" && body.value.failed).length
  return (
    <span className="flex gap-3 tabular-nums">
      {made.length > 0 && <span>{m.timeline_program_calls({ count: made.length })}</span>}
      {lost > 0 && <span className="text-fault">{m.timeline_program_failed({ count: lost })}</span>}
      {of.failed ? (
        <span className="text-fault">{m.timeline_call_failed()}</span>
      ) : of.held ? (
        <span>{m.timeline_call_held()}</span>
      ) : (
        state
      )}
    </span>
  )
}

/** What a call was given and answered with. id is the entry that tells of it. */
export function Did({ id, call }: { id: bigint; call: TimelineCall }) {
  const { name, arguments: args, result, pictures } = call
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
    <>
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
    </>
  )
}

/** The rest of a text that came cut, once somebody asks for it. */
function useRest(id: bigint, of: Passage | undefined, pick: Pick) {
  const [asked, setAsked] = useState(use(Entire))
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
      <Block title={title} code={text} language={language} whole={use(Entire)}>
        {!text && m.timeline_blank()}
      </Block>
      {whole}
    </div>
  )
}

/** Beyond this a text is folded. */
const lines = 8
const characters = 600

export function Words({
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
  const { text, whole } = useRest(id, of, pick)
  if (!text) return null
  // Only what Letterati told is opened. What somebody wrote has no head here.
  const told = long ? headed(text) : []
  const entire = use(Entire)
  if (told.length > 0)
    return (
      <>
        {told.map(({ head, facts, parts, words }, i) => (
          // oxlint-disable-next-line react/no-array-index-key -- they stay in their order
          <Fragment key={i}>
            <Facts of={{ ...head, ...facts, ...beside(parts) }} />
            {words && <p className={cn(className, "wrap-anywhere whitespace-pre-wrap")}>{words}</p>}
          </Fragment>
        ))}
        {whole}
      </>
    )
  const folds = !long && !entire && (text.length > characters || text.split("\n").length > lines)
  return (
    <>
      <p
        className={cn(
          className,
          "wrap-anywhere whitespace-pre-wrap",
          folds && !open && "line-clamp-8",
        )}
      >
        {emoji ? <Typed text={whole ? uncut(text) : text} emoji={emoji} /> : text}
      </p>
      {folds && (
        <Quiet press={() => setOpen(!open)}>{open ? m.timeline_less() : m.timeline_more()}</Quiet>
      )}
      {(open || long || entire) && whole}
    </>
  )
}
