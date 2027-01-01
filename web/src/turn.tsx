import { timestampMs } from "@bufbuild/protobuf/wkt"
import { Seal, useWords } from "@letterati/react"
import { cn } from "cn"
import { Bot, ChevronRight } from "lucide-react"
import {
  memo,
  type ReactNode,
  type RefObject,
  useContext,
  useEffect,
  useEffectEvent,
  useMemo,
  useRef,
  useState,
} from "react"

import { Block, Diff } from "@/code"
import { Elapsed, span } from "@/elapsed"
import { Files as Pictures } from "@/files"
import { wanted } from "@/lib/aside"
import { keptOf } from "@/lib/files"
import { LiveKind, useLiveOutput, useLiveTurn, withLiveSteps } from "@/lib/live"
import type { Person } from "@/lib/mention"
import { within } from "@/lib/path"
import { plain, pretty } from "@/lib/plain"
import { portraitOf } from "@/lib/portrait"
import {
  byParent,
  type Heard,
  outcome,
  outermost,
  type Run,
  runs,
  took,
  type Words,
  words,
} from "@/lib/steps"
import { useStep, useSteps } from "@/lib/turns"
import { timeOf } from "@/lib/when"
import { Article } from "@/markdown"
import { m } from "@/paraglide/messages"
import { OfTurn, SubagentRow, useSubagentPage } from "@/subagent-row"
import {
  type CodingFile,
  CodingFile_Kind as Change,
  CodingPlanItem_State as Item,
  type CodingRequest,
  CodingState as State,
  type CodingStep,
  CodingStep_Kind as Kind,
  type CodingTurn,
} from "@rpc/letterati/v1/coding_agents_pb"
import { Button } from "@/ui/button"

/** What the steps of a turn need to know of the room. */
export interface Room {
  directory: string
  /** What was said to it, by the event it is. */
  said(event: bigint): Heard | undefined
}

const line =
  "ui flex min-h-8 w-full min-w-0 items-center gap-2 text-left outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset pointer-coarse:min-h-11"

const Turned = ({ open }: { open: boolean }) => (
  <ChevronRight className={cn("size-4 shrink-0 text-muted-foreground", open && "rotate-90")} />
)

/** Lines added and taken out; nothing where there are none. */
export const Lines = ({ added, removed }: { added: number; removed: number }) => (
  <>
    {added > 0 && <span className="text-added tabular-nums"> +{added}</span>}
    {removed > 0 && <span className="text-removed tabular-nums"> −{removed}</span>}
  </>
)

/** What a coding agent did between being spoken to and what it said at its
 * end, in one line, and each step of it once that is opened. */
export function Turn({
  turn,
  who,
  named = false,
  face,
  revision,
  room,
  live,
  to,
  onFiles,
  trouble,
}: {
  turn: CodingTurn
  who: Person
  /** Others speak there too, so that its name is written out. */
  named?: boolean
  /** What lies over its portrait. */
  face?: ReactNode
  /** How far the core has told of the room. */
  revision: bigint
  room: Room
  /** Its portrait, whose light it is while it works. */
  live?: RefObject<HTMLSpanElement | null>
  /** Whom the words name that it ended with. */
  to?: string[]
  /** Shows what changed there. */
  onFiles?(): void
  /** Why it failed. */
  trouble?: ReactNode
}) {
  const [open, setOpen] = useState(false)
  const head = useRef<HTMLDivElement>(null)
  const want = wanted.use()
  const sought = want?.turnId === turn.id
  const { agents, state, steps, files, added, removed, startedAt, endedAt } = turn
  const liveEntries = useLiveTurn(state === State.RUNNING ? turn.id : undefined)
  const liveStepCount = liveEntries.filter(
    (it) =>
      !it.parent && !it.settling && (it.kind === LiveKind.THOUGHT || it.kind === LiveKind.WORDS),
  ).length
  const totalSteps = steps + liveStepCount
  const bare = totalSteps === 0
  if (sought && !bare && !open && agents.length === 0) setOpen(true)
  useEffect(() => {
    if (!sought || !bare) return
    wanted.set(undefined)
    head.current?.scrollIntoView({ block: "center" })
  }, [sought, bare])
  const own = useWords()
  const seconds = took(turn)
  const ended = {
    [State.STOPPED as number]: { word: m.turn_stopped(), look: "" },
    [State.FAILED]: { word: m.turn_failed(), look: "text-fault" },
  }[state]
  const parts = [
    named && (
      <strong key="name" className="ui-strong text-foreground">
        {who.name}
      </strong>
    ),
    !!to?.length && <span key="to">{own.to(to.join(own.between))}</span>,
    ended && (
      <span key="end" className={ended.look}>
        {ended.word}
      </span>
    ),
    totalSteps > 0 && <span key="steps">{m.turn_steps({ count: totalSteps })}</span>,
  ].filter(Boolean)
  const summary = (
    <>
      {!named && <span className="sr-only">{who.name}</span>}
      {parts}
    </>
  )
  const changed = (
    <>
      {m.turn_files({ count: files })}
      <Lines added={added} removed={removed} />
    </>
  )
  const inLine = "flex min-w-0 flex-wrap gap-x-3 text-left"
  return (
    <div className="relative grid grid-cols-[minmax(0,1fr)] gap-1">
      <div
        ref={head}
        className={cn(
          line,
          "label relative text-muted-foreground",
          totalSteps > 0 && "hover:text-foreground",
        )}
      >
        <Seal {...portraitOf(who)} portraitRef={live} />
        {parts.length === 0 && <span className="sr-only">{who.name}</span>}
        <span className="flex min-w-0 flex-wrap items-center gap-x-3">
          {totalSteps > 0 ? (
            <button
              type="button"
              aria-expanded={open}
              onClick={() => setOpen(!open)}
              // All of the line opens it, but for what lies over that.
              className={cn(
                inLine,
                "outline-none after:absolute after:inset-0 focus-visible:after:ring-2 focus-visible:after:ring-ring focus-visible:after:ring-inset",
              )}
            >
              {summary}
            </button>
          ) : (
            parts.length > 0 && <span className={inLine}>{summary}</span>
          )}
          {files > 0 &&
            (onFiles ? (
              <button
                type="button"
                onClick={onFiles}
                // With a finger one hits more than its words.
                className="relative rounded-sm outline-none after:absolute after:-inset-x-1.5 hover:text-foreground hover:underline hover:underline-offset-3 focus-visible:ring-2 focus-visible:ring-ring pointer-coarse:after:-inset-y-3"
              >
                {changed}
              </button>
            ) : (
              <span>{changed}</span>
            ))}
          {startedAt && (
            <span className="tabular-nums">
              {seconds === undefined ? <Elapsed from={timestampMs(startedAt)} /> : span(seconds)}
            </span>
          )}
        </span>
        {totalSteps > 0 && <Turned open={open} />}
        {endedAt && (
          <span className="caption ml-auto shrink-0 pl-2 tabular-nums">
            {timeOf(timestampMs(endedAt))}
          </span>
        )}
      </div>
      {open && (
        <OfTurn value={turn.id}>
          <Did turn={turn} revision={revision} room={room} />
        </OfTurn>
      )}
      {agents.length > 0 && (
        // As with the steps, nobody hears of each.
        <ul aria-live="off" className="grid grid-cols-[minmax(0,1fr)]">
          {agents.map((step) => (
            <li key={step.id}>
              <SubagentRow turnId={turn.id} step={step} />
            </li>
          ))}
        </ul>
      )}
      {sought && !agents.some((a) => a.id === want.stepId) && agents.length > 0 && (
        <Find turn={turn} revision={revision} step={want.stepId} own={() => setOpen(true)} />
      )}
      {trouble}
      {face}
    </div>
  )
}

/** Finds out whose step it is that is sought. One that a subagent did is not among
 * those of the turn, and leads to the line of that subagent. */
function Find({
  turn,
  revision,
  step,
  own,
}: {
  turn: CodingTurn
  revision: bigint
  step: bigint
  /** It is one of the turn, or nobody knows. */
  own(): void
}) {
  const { steps, error } = useSteps(turn, revision)
  const found = useEffectEvent((sought: bigint) => {
    const by = steps && outermost(steps, sought)
    const want = wanted.get()
    if (want && by && by.id !== sought) wanted.set({ ...want, stepId: by.id })
    else own()
  })
  const known = !!steps || !!error
  useEffect(() => {
    if (known) found(step)
  }, [known, step])
  return null
}

function Did({ turn, revision, room }: { turn: CodingTurn; revision: bigint; room: Room }) {
  const { steps, known, error, retry } = useSteps(turn, revision)
  const live = useLiveTurn(turn.id)
  const all = useMemo(() => steps && byParent(steps), [steps])
  const shown = useMemo(
    () => withLiveSteps(all?.get(0n) ?? nothing, live, "", known, revision),
    [all, live, known, revision],
  )
  const want = wanted.use()
  // One that the list does not have is not waited for.
  const lost = want?.turnId === turn.id && !!steps && !steps.some((s) => s.id === want.stepId)
  useEffect(() => {
    if (lost) wanted.set(undefined)
  }, [lost])
  if (!all && (turn.steps > 0 || shown.length === 0))
    return error ? (
      <div className="flex items-center gap-3">
        <p role="alert" className="ui text-stuck">
          {m.step_failed_load()}
        </p>
        <Button variant="outline" size="sm" className="max-md:h-11" onClick={retry}>
          {m.first_again()}
        </Button>
      </div>
    ) : (
      <p className="ui text-muted-foreground">{m.turn_loading()}</p>
    )
  return (
    // Whoever has the page read out hears what is said, not each step.
    <div aria-live="off">
      <Steps steps={shown} room={room} />
    </div>
  )
}

const nothing: CodingStep[] = []

/** Drawn anew only with new steps, not with every word of the core. */
export const Steps = memo(function Steps({ steps, room }: { steps: CodingStep[]; room: Room }) {
  return (
    <ol className="border-l-2 pl-2">
      {runs(steps).map((run) => (
        <li
          key={
            run.fold ? `fold:${run.steps[0]!.id}` : run.steps[0]!.key || String(run.steps[0]!.id)
          }
          className="[contain-intrinsic-height:auto_2rem] [content-visibility:auto]"
        >
          {run.fold ? <Fold {...run} room={room} /> : <One step={run.steps[0]!} room={room} />}
        </li>
      ))}
    </ol>
  )
})

const One = ({ step, room }: { step: CodingStep; room: Room }) =>
  step.kind === Kind.AGENT ? <Sent step={step} /> : <Step step={step} room={room} />

/** Where a subagent was sent out, among the steps around it. How it stands is said by its
 * line below them. */
function Sent({ step }: { step: CodingStep }) {
  const page = useSubagentPage()
  return (
    <button
      type="button"
      onClick={() => page?.open(step)}
      className={cn(line, "px-1 hover:bg-muted")}
    >
      <Bot className="size-4 shrink-0 text-muted-foreground" />
      <span className="min-w-0 flex-1 truncate">
        <Sentence of={words(step)} />
      </span>
    </button>
  )
}

/** Many of one kind. */
function Fold({ steps, fold, room }: Run & { room: Room }) {
  const [open, setOpen] = useState(false)
  const want = wanted.use()?.stepId
  if (want !== undefined && !open && steps.some((s) => s.id === want)) setOpen(true)
  const bad = steps.filter((s) => outcome(s)).length
  return (
    <>
      <button
        type="button"
        aria-expanded={open}
        onClick={() => setOpen(!open)}
        className={cn(line, "px-1 hover:bg-muted")}
      >
        <Turned open={open} />
        <span className="min-w-0 flex-1 truncate">{fold}</span>
        {bad > 0 && (
          <span className="label shrink-0 text-fault">{m.steps_not_well({ count: bad })}</span>
        )}
      </button>
      {open && (
        <ol className="pl-4">
          {steps.map((step) => (
            <li key={step.id}>
              <One step={step} room={room} />
            </li>
          ))}
        </ol>
      )}
    </>
  )
}

/** A sentence with a command or the name of a file in the type of those. */
export function Sentence({ of: { say, what, code } }: { of: Words }) {
  if (!what || !code) return say({ what: what ?? "" })
  // Where it stands in the sentence is for each language to say.
  const [before, after] = say({ what: "\u0000" }).split("\u0000")
  return (
    <>
      {before}
      <code className="code mx-0.5">{what}</code>
      {after}
    </>
  )
}

/** Shorter than this, nobody asks how long it took. */
const quick = 5

/** There is nothing to see of these but what the line says. */
const flat = new Set([Kind.COMPACT, Kind.HEARD])

const Step = memo(function Step({ step, room }: { step: CodingStep; room: Room }) {
  const [open, setOpen] = useState(false)
  const button = useRef<HTMLButtonElement>(null)
  const sought = wanted.use()?.stepId === step.id
  if (sought && !open) setOpen(true)
  useEffect(() => {
    if (!sought) return
    button.current?.scrollIntoView({ block: "center" })
    button.current?.focus({ preventScroll: true })
    wanted.set(undefined)
  }, [sought])
  const { kind, state, startedAt } = step
  const how = outcome(step)
  const seconds = took(step)
  const quiet = kind === Kind.THOUGHT || kind === Kind.NOTICE
  const row = (
    <>
      {flat.has(kind) ? <span className="size-4 shrink-0" /> : <Turned open={open} />}
      <span
        className={cn(
          "min-w-0 flex-1 truncate",
          kind === Kind.WORDS && "note",
          quiet && "text-muted-foreground",
        )}
      >
        <Sentence
          of={words(step, room.directory, kind === Kind.HEARD ? room.said(step.event) : undefined)}
        />
        {kind === Kind.EDIT && (
          <span className="label">
            <Lines added={sum(step.files, "added")} removed={sum(step.files, "removed")} />
          </span>
        )}
      </span>
      <span className="label flex shrink-0 gap-x-3 text-muted-foreground tabular-nums">
        {how && <span className={cn(state === State.FAILED && "text-fault")}>{how}</span>}
        {state === State.RUNNING && startedAt && kind !== Kind.ASKED ? (
          <span className="text-working">
            <Elapsed from={timestampMs(startedAt)} />
          </span>
        ) : (
          seconds !== undefined && seconds >= quick && kind !== Kind.ASKED && span(seconds)
        )}
      </span>
    </>
  )
  if (flat.has(kind)) return <p className={cn(line, "px-1")}>{row}</p>
  return (
    <>
      <button
        ref={button}
        type="button"
        aria-expanded={open}
        onClick={() => setOpen(!open)}
        className={cn(line, "px-1 hover:bg-muted")}
      >
        {row}
      </button>
      {open && (
        <div className="grid grid-cols-[minmax(0,1fr)] gap-3 pt-1 pr-1 pb-4 pl-7 max-md:pl-2">
          <Seen step={step} />
          <Whole step={step} room={room} />
        </div>
      )}
    </>
  )
})

const sum = (files: CodingFile[], of: "added" | "removed") => files.reduce((n, f) => n + f[of], 0)

/** The pictures its model was shown, which a list has already. */
const Seen = ({ step: { pictures, picturesUnkept: unkept } }: { step: CodingStep }) => (
  <>
    {pictures.length > 0 && <Pictures files={pictures.map(keptOf)} among="steps" />}
    {unkept > 0 && (
      <p className="ui text-muted-foreground">{m.step_pictures_unkept({ count: unkept })}</p>
    )}
  </>
)

/** All there is of a step. */
function Whole({ step: brief, room }: { step: CodingStep; room: Room }) {
  const turnId = useContext(OfTurn)
  const { step: loaded, error } = useStep(brief)
  const liveOutput = useLiveOutput(
    turnId,
    brief.kind === Kind.COMMAND && brief.state === State.RUNNING ? brief.key : "",
  )
  // Keep the live text on screen while GetStep fetches right after a streaming Thought/Words commits.
  const [kept, setKept] = useState("")
  const nextText = loaded?.text || (!brief.brief ? brief.text : "")
  if (nextText && nextText !== kept) setKept(nextText)
  const step =
    loaded ??
    (brief.brief &&
    (brief.kind === Kind.THOUGHT || brief.kind === Kind.WORDS) &&
    (kept || brief.text)
      ? { ...brief, text: kept || brief.text }
      : undefined)
  if (!step)
    return error ? (
      <p role="alert" className="ui text-stuck">
        {m.step_failed_load()}
      </p>
    ) : null
  const { kind, state, text, detail, name, output, outputCut } = step
  const shownOutput =
    kind === Kind.COMMAND && state === State.RUNNING ? liveOutput || output : output
  const printed = (title?: string) => (
    <Block title={title} code={shownOutput} fromEnd>
      {!shownOutput && state !== State.RUNNING
        ? m.step_no_output()
        : outputCut && m.step_output_cut()}
    </Block>
  )
  switch (kind) {
    case Kind.COMMAND:
      return (
        <>
          <Run command={step.command} directory={step.directory} room={room} />
          {printed()}
        </>
      )
    case Kind.EDIT:
      return <Files files={step.files} room={room} />
    case Kind.WORDS:
    case Kind.THOUGHT:
    case Kind.NOTICE:
      return <Article>{text}</Article>
    case Kind.PLAN:
      return <Plan of={step} />
    case Kind.ASKED:
      return (
        step.request && (
          <>
            <Missing request={step.request} />
            <Wanted request={step.request} room={room} />
            <Besides request={step.request} />
          </>
        )
      )
    default:
      return (
        <>
          {detail && <Block code={detail} />}
          {step.input && <Block title={m.step_input()} code={pretty(step.input)} language="json" />}
          {(output || (kind === Kind.TOOL && step.pictures.length === 0)) &&
            printed(m.space_log_output())}
          {!detail && !step.input && !output && kind !== Kind.TOOL && <Block code={name} />}
        </>
      )
  }
}

/** A command, and where it runs if that is not where the room is at work. */
const Run = ({ command, directory, room }: { command: string; directory: string; room: Room }) => (
  <Block code={command} language="sh">
    {directory && directory !== room.directory && m.ask_in({ directory: plain(directory) })}
  </Block>
)

const kinds: Partial<Record<Change, () => string>> = {
  [Change.CREATE]: m.file_created,
  [Change.DELETE]: m.file_deleted,
}

/** More than these are opened one by one. */
const several = 5

export const Files = ({ files, room }: { files: CodingFile[]; room: Room }) =>
  files.map(({ path, from, kind, diff, added, removed }) => (
    <details
      key={path}
      open={files.length <= several}
      className="group/file grid grid-cols-[minmax(0,1fr)]"
    >
      <summary className="ui flex min-h-8 cursor-pointer list-none items-center gap-2 outline-none focus-visible:ring-2 focus-visible:ring-ring pointer-coarse:min-h-11">
        <ChevronRight className="size-4 shrink-0 text-muted-foreground group-open/file:rotate-90" />
        <span className="min-w-0 wrap-anywhere">
          <code className="code">{plain(within(room.directory, path))}</code>
          <span className="label text-muted-foreground">
            {kinds[kind] && ` ${kinds[kind]()}`}
            {from && ` ${m.file_moved({ from: plain(within(room.directory, from)) })}`}
            <Lines added={added} removed={removed} />
          </span>
        </span>
      </summary>
      {diff ? (
        <Diff path={path}>{diff}</Diff>
      ) : (
        <p className="ui text-muted-foreground">{m.file_no_diff()}</p>
      )}
    </details>
  ))

const marks: Record<Item, { mark: string; word: () => string; look: string }> = {
  [Item.UNSPECIFIED]: { mark: "○", word: m.plan_open, look: "text-muted-foreground" },
  [Item.OPEN]: { mark: "○", word: m.plan_open, look: "text-muted-foreground" },
  [Item.DOING]: { mark: "●", word: m.plan_doing, look: "text-working" },
  [Item.DONE]: { mark: "✓", word: m.plan_done, look: "text-done" },
}

const Plan = ({ of: { plan } }: { of: CodingStep }) => (
  <ul className="ui grid gap-1">
    {plan.map(({ text, state }, i) => {
      const { mark, word, look } = marks[state]
      return (
        // oxlint-disable-next-line react/no-array-index-key -- it is known by its place
        <li key={i} className="flex gap-2">
          <span aria-hidden className={cn("w-4 shrink-0 text-center", look)}>
            {mark}
          </span>
          <span className="sr-only">{word()}</span>
          <span
            className={cn("min-w-0 wrap-anywhere", state === Item.DONE && "text-muted-foreground")}
          >
            {plain(text)}
          </span>
        </li>
      )
    })}
  </ul>
)

/** That not even the core has all of it. */
export const Missing = ({ request: { cut } }: { request: CodingRequest }) =>
  cut && <p className="ui text-pretty text-stuck">{m.ask_cut()}</p>

/** What approving a command or a change allows besides, in the vendor's words.
 * With a tool, these are what it is used with. */
export const Besides = ({ request: { kind, input } }: { request: CodingRequest }) =>
  input &&
  (kind === Kind.COMMAND || kind === Kind.EDIT) && (
    <Block title={m.ask_also()} code={pretty(input)} language="json" />
  )

/** What it asks for, and what it and the user said about it. */
export const Wanted = ({ request, room }: { request: CodingRequest; room: Room }) => {
  const { kind, command, directory, files, name, input, why, reason } = request
  return (
    <>
      {kind === Kind.COMMAND ? (
        <Run command={command} directory={directory} room={room} />
      ) : kind === Kind.EDIT ? (
        <Files files={files} room={room} />
      ) : (
        <Block code={input ? pretty(input) : name} language={input && "json"} />
      )}
      {why && <p className="ui wrap-anywhere">{m.ask_why({ why: plain(why) })}</p>}
      {reason && <p className="ui wrap-anywhere">{m.reason_yours({ reason })}</p>}
    </>
  )
}
