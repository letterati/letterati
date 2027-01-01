import { timestampMs } from "@bufbuild/protobuf/wkt"
import { cn } from "cn"
import {
  ArrowDown,
  ArrowLeft,
  Bot,
  Brain,
  ChevronLeft,
  ChevronRight,
  FileSearch,
  Globe,
  Image,
  Info,
  ListChecks,
  type LucideIcon,
  MessageSquare,
  Minimize2,
  Pencil,
  SquareTerminal,
  UserCheck,
  Wrench,
} from "lucide-react"
import {
  memo,
  type ReactNode,
  createElement,
  useCallback,
  useContext,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from "react"

import { Say } from "@/aside-work"
import { span } from "@/elapsed"
import { One as Large, pictureOf } from "@/files"
import { atStep, look, ofTurn, useView, type View } from "@/lib/aside"
import { type Kept, keptOf } from "@/lib/files"
import { useLiveOutput, useLiveTurn, withLiveSteps } from "@/lib/live"
import { plain } from "@/lib/plain"
import {
  byParent,
  counted,
  current,
  final,
  flat,
  keyOf,
  outcome,
  outermost,
  type Part,
  parts,
  runs,
  took,
} from "@/lib/steps"
import { useStep, useSteps } from "@/lib/turns"
import type { Turns } from "@/lib/weave"
import { when } from "@/lib/when"
import { m } from "@/paraglide/messages"
import { OfTurn, SubagentRow, useSubagentPage } from "@/subagent-row"
import { Files, Lines, type Room, Said, Stood, sum, Typed, Whole } from "@/turn"
import {
  CodingState as State,
  type CodingStep,
  CodingStep_Kind as Kind,
  type CodingTurn,
} from "@rpc/letterati/v1/coding_agents_pb"
import { Button } from "@/ui/button"
import { ToggleGroup, ToggleGroupItem } from "@/ui/toggle-group"

const nothing: CodingStep[] = []

const icons: Partial<Record<Kind, LucideIcon>> = {
  [Kind.WORDS]: MessageSquare,
  [Kind.THOUGHT]: Brain,
  [Kind.COMMAND]: SquareTerminal,
  [Kind.EDIT]: Pencil,
  [Kind.LOOK]: FileSearch,
  [Kind.WEB]: Globe,
  [Kind.AGENT]: Bot,
  [Kind.PLAN]: ListChecks,
  [Kind.COMPACT]: Minimize2,
  [Kind.NOTICE]: Info,
  [Kind.HEARD]: MessageSquare,
  [Kind.ASKED]: UserCheck,
}
const Sign = ({ of: { kind, pictures } }: { of: CodingStep }) =>
  createElement(pictures.length > 0 ? Image : (icons[kind] ?? Wrench), {
    "aria-hidden": true,
    className: "size-4 shrink-0 text-muted-foreground",
  })

const row =
  "ui flex min-h-8 w-full min-w-0 items-center gap-2 px-3 text-left outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset aria-[current]:bg-accent pointer-coarse:min-h-11"

/** A picture that its model was shown, and the step in which it was. */
interface Shown {
  step: CodingStep
  file: Kept
}

/** The room in which the steps were done. */
export interface Of {
  /** How far the core has told of the coding agent whose turn it is. */
  revision(turn?: CodingTurn): bigint
  place: Room
}

/** What a coding agent did in a turn, the one that runs or any other: its steps, and all
 * of the one that is looked at. */
export function StepsOf({
  room: id,
  turns,
  revision,
  place,
  shown,
  covers,
}: Of & {
  room: string
  turns?: Turns
  shown: boolean
  /** The pane lies over the conversation, and has the way back on its top. */
  covers: boolean
}) {
  const { turn: chosen } = useView(id)
  const last = turns?.turns.at(-1)
  const turnId = chosen ?? last?.id
  if (!turnId) return <Say>{turns ? m.steps_none() : m.turn_loading()}</Say>
  const turn = turns?.turns.find((t) => t.id === turnId)
  return (
    <OfTurn value={turnId}>
      <Turn
        key={turnId}
        room={id}
        turnId={turnId}
        turn={turn}
        runs={last?.state === State.RUNNING ? last.id : undefined}
        revision={revision(turn)}
        place={place}
        shown={shown}
        covers={covers}
      />
    </OfTurn>
  )
}

function Turn({
  room,
  turnId,
  turn,
  runs: running,
  revision,
  place,
  shown,
  covers,
}: {
  room: string
  turnId: string
  /** Not there if it is older than what was said on the page. */
  turn?: CodingTurn
  /** The turn that runs. */
  runs?: string
  revision: bigint
  place: Room
  shown: boolean
  covers: boolean
}) {
  const view = useView(room)
  const { steps, known, error, retry } = useSteps({ id: turnId }, revision, shown)
  const live = useLiveTurn(shown ? turnId : undefined)
  const own = useMemo(
    () => withLiveSteps((steps && byParent(steps).get(0n)) ?? nothing, live, "", known, revision),
    [steps, live, known, revision],
  )
  const pictures = useMemo(
    () => own.flatMap((step) => step.pictures.map((file): Shown => ({ step, file: keptOf(file) }))),
    [own],
  )
  const runsNow = running === turnId
  const step = view.step ? find(steps, own, view.step) : runsNow ? current(own) : final(own)
  const key = step && keyOf(step)
  const choose = useCallback(
    (to: CodingStep, picture?: string) =>
      look(room, (now) => ({
        ...atStep({ turnId, stepId: to.id }),
        step: { id: to.id, key: to.key },
        picture,
        pictures: now.pictures,
      })),
    [room, turnId],
  )

  const content = useRef<HTMLElement>(null)
  const list = useRef<HTMLDivElement>(null)
  // Where one lies over the other, what was pressed is gone with the one that is left.
  const was = useRef(view.front)
  useEffect(() => {
    if (was.current === view.front) return
    was.current = view.front
    if (document.activeElement && document.activeElement !== document.body) return
    const to = view.front
      ? content.current
      : list.current?.querySelector<HTMLElement>("[aria-current]")
    to?.focus({ preventScroll: true })
  }, [view.front])

  // What was chosen elsewhere may be far down.
  const sought = own.length > 0 && view.step ? key : undefined
  useEffect(() => {
    if (sought) list.current?.querySelector("[aria-current]")?.scrollIntoView({ block: "nearest" })
  }, [sought])

  // While it goes on with the coding agent and one is at the end, one stays there.
  const atEnd = useRef(true)
  const follows = runsNow && !view.step
  const seen = useRef(own)
  useLayoutEffect(() => {
    seen.current = own
    if (follows && atEnd.current && list.current) list.current.scrollTop = list.current.scrollHeight
  }, [follows, own])

  if (!steps && (error || !turn || turn.steps > 0) && own.length === 0)
    return error ? (
      <div className="flex items-center gap-3 px-4 py-3">
        <p role="alert" className="ui text-stuck">
          {m.step_failed_load()}
        </p>
        <Button variant="outline" size="sm" className="max-md:h-11" onClick={retry}>
          {m.first_again()}
        </Button>
      </div>
    ) : (
      <Say>{m.turn_loading()}</Say>
    )
  // One that the core has not told of yet may still come.
  const lost = !!view.step && !step && !!steps
  const now = runsNow ? current(own) : undefined
  const back = running !== undefined && (!now || keyOf(now) !== key)
  return (
    // Where the pane covers the conversation, the list and the step cover each other, too.
    <div className={cn("flex min-h-0 flex-1 flex-col", !covers && "@container")}>
      {back && (
        <div className="flex min-h-10 shrink-0 items-center border-b bg-muted/50 px-1.5 max-md:min-h-12">
          <Button
            variant="ghost"
            size="sm"
            className="max-md:h-11 pointer-coarse:h-11"
            onClick={() => look(room, ofTurn(undefined, view.front))}
          >
            <span aria-hidden className="size-1.75 rounded-full bg-working" />
            {m.steps_now()}
          </Button>
        </div>
      )}
      <div className="grid min-h-0 flex-1 grid-cols-[minmax(0,1fr)] grid-rows-[minmax(0,1fr)] @min-[50rem]:grid-cols-[18rem_minmax(0,1fr)] @min-[64rem]:grid-cols-[21rem_minmax(0,1fr)]">
        <div className={cn("flex min-h-0 flex-col", view.front && "hidden @min-[50rem]:flex")}>
          <Head turn={turn} count={counted(own)} room={room} view={view} pictures={pictures} />
          <div
            ref={list}
            // Whoever has the page read out hears what is said, not each step.
            aria-live="off"
            className="min-h-0 flex-1 overflow-y-auto overscroll-contain pb-3"
            onScroll={({ currentTarget: el }) => {
              atEnd.current = el.scrollHeight - el.scrollTop - el.clientHeight < near
            }}
          >
            {view.pictures && pictures.length > 0 ? (
              <Thumbnails all={pictures} at={view.picture} choose={choose} />
            ) : own.length === 0 ? (
              <Say>{m.subagent_no_steps()}</Say>
            ) : (
              <Parts steps={own} at={key} pinned={!!view.step} place={place} choose={choose} />
            )}
          </div>
        </div>
        <section
          ref={content}
          tabIndex={-1}
          aria-label={m.step_whole()}
          className={cn(
            "flex min-h-0 flex-col outline-none @min-[50rem]:border-l",
            !view.front && "hidden @min-[50rem]:flex",
          )}
        >
          {step ? (
            <Content
              key={keyOf(step)}
              step={step}
              steps={own}
              turn={turn}
              turnId={turnId}
              pictures={pictures}
              picture={view.picture}
              place={place}
              choose={choose}
              back={covers ? undefined : () => look(room, { front: false })}
            />
          ) : (
            lost && <Say>{m.step_lost()}</Say>
          )}
        </section>
      </div>
    </div>
  )
}

/** The step that was chosen, or the one of the coding agent's own in which it was done. */
function find(steps: CodingStep[] | undefined, own: CodingStep[], { id, key }: View["step"] & {}) {
  if (id === 0n) return own.find((s) => s.key === key)
  const outer = steps && outermost(steps, id)
  return outer && own.find((s) => s.id === outer.id)
}

/** What the turn came to, and whether all of it is listed or what it looked at. */
function Head({
  turn,
  count,
  room,
  view,
  pictures,
}: {
  turn?: CodingTurn
  count: number
  room: string
  view: View
  pictures: Shown[]
}) {
  const seconds = turn && took(turn)
  const at = turn?.startedAt && when(timestampMs(turn.startedAt))
  return (
    <div className="flex min-h-10 shrink-0 items-center gap-2 border-b px-3 py-1">
      <p className="label min-w-0 flex-1 truncate text-muted-foreground tabular-nums">
        {[at, m.turn_steps({ count }), seconds !== undefined && span(seconds)]
          .filter(Boolean)
          .join(" · ")}
      </p>
      {pictures.length > 0 && (
        <ToggleGroup
          aria-label={m.steps_which()}
          variant="outline"
          size="sm"
          spacing={0}
          value={[view.pictures ? "pictures" : "all"]}
          onValueChange={([to]) => to && look(room, { pictures: to === "pictures" })}
        >
          <ToggleGroupItem value="all" className="max-md:h-11 pointer-coarse:h-11">
            {m.steps_all()}
          </ToggleGroupItem>
          <ToggleGroupItem
            value="pictures"
            className="tabular-nums max-md:h-11 pointer-coarse:h-11"
          >
            {m.steps_pictures({ count: pictures.length })}
          </ToggleGroupItem>
        </ToggleGroup>
      )}
    </div>
  )
}

/** How near its end a list goes on with what is new, in pixels. */
const near = 40

interface Listed {
  /** The one that is looked at. */
  at?: string
  place: Room
  choose(step: CodingStep, picture?: string): void
}

/** The steps under what was said before them. Of all but the last one sees only that and
 * what it looked at, unless what was chosen is in it. */
function Parts({ steps, pinned, ...of }: Listed & { steps: CodingStep[]; pinned: boolean }) {
  const [turned, setTurned] = useState<Readonly<Record<string, boolean>>>({})
  const all = parts(steps)
  return all.map((part, i) => {
    const key = part.words ? keyOf(part.words) : "start"
    const has = pinned && part.steps.some((s) => keyOf(s) === of.at)
    const open = turned[key] ?? (has || i === all.length - 1)
    return (
      <OnePart
        key={key}
        part={part}
        open={open}
        turn={() => setTurned({ ...turned, [key]: !open })}
        {...of}
      />
    )
  })
}

function OnePart({
  part: { words, steps },
  open,
  turn,
  ...of
}: Listed & { part: Part; open: boolean; turn(): void }) {
  const count = counted(steps)
  const files = new Set(steps.flatMap((s) => s.files.map((f) => f.path))).size
  const edits = steps.flatMap((s) => s.files)
  const bad = steps.filter((s) => s.kind !== Kind.ASKED && outcome(s)).length
  const facts = (
    <>
      {m.turn_steps({ count })}
      {files > 0 && (
        <>
          {" · "}
          {m.turn_files({ count: files })}
          <Lines added={sum(edits, "added")} removed={sum(edits, "removed")} />
        </>
      )}
      {bad > 0 && <span className="text-fault"> · {m.steps_not_well({ count: bad })}</span>}
    </>
  )
  const looked = steps.filter((s) => s.pictures.length > 0)
  const list = !open
    ? looked.length > 0 && (
        <Looks>
          {looked.map((step) => (
            <LookedAt key={keyOf(step)} step={step} choose={of.choose} />
          ))}
        </Looks>
      )
    : steps.length > 0 && (
        <ol className="grid grid-cols-[minmax(0,1fr)]">
          {runs(steps).map((run) => (
            <li key={run.fold ? `fold:${run.steps[0]!.id}` : keyOf(run.steps[0]!)}>
              {run.fold ? (
                <Fold steps={run.steps} {...of}>
                  {run.fold}
                </Fold>
              ) : (
                <One step={run.steps[0]!} chosen={keyOf(run.steps[0]!) === of.at} {...of} />
              )}
            </li>
          ))}
        </ol>
      )
  if (!words)
    return (
      <>
        {!open && <Folded turn={turn}>{facts}</Folded>}
        {list}
      </>
    )
  return (
    <section className="grid grid-cols-[minmax(0,1fr)] border-t pb-1 first:border-t-0">
      {steps.length > 0 ? (
        <button
          type="button"
          aria-expanded={open}
          onClick={turn}
          className="grid grid-cols-[1rem_minmax(0,1fr)] gap-x-2 px-3 py-2 text-left outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset"
        >
          <ChevronRight
            className={cn("mt-0.75 size-4 text-muted-foreground", open && "rotate-90")}
          />
          <span className="grid gap-0.5">
            <span className={cn("note wrap-anywhere", !open && "line-clamp-2")}>
              <Words step={words} whole={open} />
            </span>
            <span className="caption text-muted-foreground tabular-nums">{facts}</span>
          </span>
        </button>
      ) : (
        <p className="note py-2 pr-3 pl-9 wrap-anywhere">
          <Words step={words} whole />
        </p>
      )}
      {list}
    </section>
  )
}

/** What it did before it had said anything. */
const Folded = ({ turn, children }: { turn(): void; children: ReactNode }) => (
  <button
    type="button"
    aria-expanded={false}
    onClick={turn}
    className={cn(row, "text-muted-foreground")}
  >
    <ChevronRight className="size-4 shrink-0" />
    <span className="caption tabular-nums">{children}</span>
  </button>
)

/** What it said, as one reads over it, without the marks around single words. */
function Words({ step, whole }: { step: CodingStep; whole: boolean }) {
  // The list may have only the beginning.
  const { step: loaded } = useStep(whole ? step : { ...step, brief: false })
  return plain((loaded ?? step).text).replaceAll(/(\*\*|__|`)(.+?)\1/g, "$2")
}

/** Many of one kind. */
function Fold({ steps, children, ...of }: Listed & { steps: CodingStep[]; children: ReactNode }) {
  const [turned, setTurned] = useState<boolean>()
  const has = steps.some((s) => keyOf(s) === of.at)
  const open = turned ?? has
  const bad = steps.filter((s) => outcome(s)).length
  return (
    <>
      <button type="button" aria-expanded={open} onClick={() => setTurned(!open)} className={row}>
        <ChevronRight
          className={cn("size-4 shrink-0 text-muted-foreground", open && "rotate-90")}
        />
        <span className="min-w-0 flex-1 truncate">{children}</span>
        {bad > 0 && (
          <span className="label shrink-0 text-fault">{m.steps_not_well({ count: bad })}</span>
        )}
      </button>
      {open && (
        <ol className="grid grid-cols-[minmax(0,1fr)] pl-4">
          {steps.map((step) => (
            <li key={keyOf(step)}>
              <One step={step} chosen={keyOf(step) === of.at} {...of} />
            </li>
          ))}
        </ol>
      )}
    </>
  )
}

/** A step in the list, with what it looked at below it. */
const One = memo(function One({
  step,
  chosen,
  place,
  choose,
}: Omit<Listed, "at"> & { step: CodingStep; chosen: boolean }) {
  const page = useSubagentPage()
  const line = (
    <>
      <Sign of={step} />
      <Said step={step} room={place} />
      <Stood step={step} />
    </>
  )
  if (flat.has(step.kind)) return <p className={cn(row, "hover:bg-transparent")}>{line}</p>
  return (
    <>
      <button
        type="button"
        aria-current={chosen || undefined}
        onClick={() => (step.kind === Kind.AGENT && page ? page.open(step) : choose(step))}
        className={row}
      >
        {line}
      </button>
      {step.pictures.length > 0 && (
        <Looks>
          <LookedAt step={step} choose={choose} />
        </Looks>
      )}
    </>
  )
})

const Looks = ({ children }: { children: ReactNode }) => (
  <div className="flex flex-wrap gap-1.5 pr-3 pb-2 pl-9">{children}</div>
)

const LookedAt = ({ step, choose }: { step: CodingStep; choose: Listed["choose"] }) =>
  step.pictures.map((file) => (
    <Thumbnail key={file.id} file={keptOf(file)} open={() => choose(step, file.id)} />
  ))

const Thumbnail = ({
  file,
  chosen,
  className = "w-28",
  open,
}: {
  file: Kept
  chosen?: boolean
  className?: string
  open(): void
}) => (
  <button
    type="button"
    aria-label={m.files_open({ name: file.name })}
    aria-current={chosen || undefined}
    onClick={open}
    className={cn(
      "relative aspect-video overflow-hidden border bg-muted outline-none focus-visible:ring-3 focus-visible:ring-ring aria-[current]:ring-2 aria-[current]:ring-ring",
      className,
    )}
  >
    <img
      src={pictureOf(file)}
      alt=""
      decoding="async"
      loading="lazy"
      className="absolute inset-0 size-full object-cover object-top"
    />
  </button>
)

/** All that it looked at in the turn. */
const Thumbnails = ({
  all,
  at,
  choose,
}: {
  all: Shown[]
  at?: string
  choose: Listed["choose"]
}) => (
  <ul className="grid grid-cols-2 gap-x-2 gap-y-3 p-3">
    {all.map(({ step, file }) => (
      <li key={file.id} className="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-1">
        <Thumbnail
          file={file}
          chosen={file.id === at}
          className="w-full"
          open={() => choose(step, file.id)}
        />
        <span className="caption flex gap-2 text-muted-foreground">
          <span className="min-w-0 flex-1 truncate">{file.name}</span>
          {step.startedAt && (
            <span className="shrink-0 tabular-nums">{when(timestampMs(step.startedAt))}</span>
          )}
        </span>
      </li>
    ))}
  </ul>
)

/** All of the step that is looked at. */
function Content({
  step,
  steps,
  turn,
  turnId,
  pictures,
  picture,
  place,
  choose,
  back,
}: {
  step: CodingStep
  steps: CodingStep[]
  turn?: CodingTurn
  turnId: string
  pictures: Shown[]
  picture?: string
  place: Room
  choose: Listed["choose"]
  /** To the list, where that is not done elsewhere. */
  back?(): void
}) {
  const { kind, startedAt } = step
  const scrolls = "min-h-0 flex-1 overflow-y-auto overscroll-contain px-4 py-3"
  return (
    <>
      <div className="flex min-h-10 shrink-0 items-center gap-2 border-b px-4 py-1.5">
        {back && (
          <Button
            variant="ghost"
            size="icon"
            aria-label={m.steps_back()}
            className="max-md:size-11 pointer-coarse:size-11 -ml-2.5 @min-[50rem]:hidden"
            onClick={back}
          >
            <ArrowLeft />
          </Button>
        )}
        <Sign of={step} />
        <h3 className="ui flex min-w-0 flex-1">
          <Said step={step} room={place} whole={short(step)} />
        </h3>
        <Stood step={step} />
        {startedAt && (
          <span className="label shrink-0 text-muted-foreground tabular-nums">
            {when(timestampMs(startedAt))}
          </span>
        )}
      </div>
      {step.pictures.length > 0 ? (
        <Looked
          step={step}
          steps={steps}
          all={pictures}
          picture={picture}
          place={place}
          choose={choose}
          className={scrolls}
        />
      ) : kind === Kind.COMMAND ? (
        <Command step={step} place={place} />
      ) : kind === Kind.EDIT ? (
        <div className={scrolls}>
          <Edit step={step} place={place} />
        </div>
      ) : kind === Kind.AGENT ? (
        <div className={cn(scrolls, "grid content-start gap-3")}>
          {/* Of several that were sent out together, each is as much what goes on. */}
          <ul className="grid grid-cols-[minmax(0,1fr)]">
            {(step.state === State.RUNNING
              ? steps.filter((s) => s.kind === Kind.AGENT && s.state === State.RUNNING)
              : [turn?.agents.find((a) => a.id === step.id) ?? step]
            ).map((one) => (
              <li key={one.id}>
                <SubagentRow turnId={turnId} step={one} />
              </li>
            ))}
          </ul>
        </div>
      ) : (
        <div className={cn(scrolls, "grid content-start gap-3")}>
          <Whole step={step} room={place} />
        </div>
      )}
    </>
  )
}

function Edit({ step: brief, place }: { step: CodingStep; place: Room }) {
  const { step, error } = useStep(brief)
  if (!step) return error && <NotRead />
  return <Files files={step.files} room={place} whole />
}

const NotRead = () => (
  <p role="alert" className="ui text-stuck">
    {m.step_failed_load()}
  </p>
)

/** A command that the line over the step has as a whole. */
const short = ({ kind, command }: CodingStep) =>
  kind === Kind.COMMAND && command.length <= 200 && !command.trim().includes("\n")

/** A command, and below it what it prints, which has all of the room that is left. */
function Command({ step: brief, place }: { step: CodingStep; place: Room }) {
  const { step: loaded, error } = useStep(brief)
  const { key, state } = brief
  const turnId = useContext(OfTurn)
  const live = useLiveOutput(turnId, key)
  const step = loaded ?? brief
  const elsewhere = !!step.directory && step.directory !== place.directory
  const running = state === State.RUNNING || !!live
  // Between the last of what came and all of it, what there was stays.
  const [last, setLast] = useState("")
  const late = !running && loaded?.state === State.RUNNING
  const text = live || (!loaded || late ? last : step.output)
  if (text && text !== last) setLast(text)
  return (
    <div className="flex min-h-0 flex-1 flex-col">
      {(!short(brief) || elsewhere) && (
        <div className="max-h-[35%] shrink-0 overflow-y-auto border-b px-4 py-3">
          <Typed command={step.command} directory={step.directory} room={place} />
        </div>
      )}
      {error && !text && (
        <div className="px-4 py-3">
          <NotRead />
        </div>
      )}
      {!text && !running && loaded && !late && <Say>{m.step_no_output()}</Say>}
      {step.outputCut && !live && (
        <p className="caption shrink-0 px-4 pt-2 text-muted-foreground">{m.step_output_cut()}</p>
      )}
      {text && <Printed text={text} />}
    </div>
  )
}

/** What a program prints. It goes on with the newest lines until one scrolls up to read:
 * then it stands still, also where the oldest lines are dropped meanwhile. */
function Printed({ text }: { text: string }) {
  const box = useRef<HTMLElement>(null)
  const [held, setHeld] = useState<string>()
  const shown = held ?? text
  const seen = useRef(shown)
  useLayoutEffect(() => {
    seen.current = shown
    if (held === undefined) box.current!.scrollTop = box.current!.scrollHeight
  }, [shown, held])
  return (
    <div className="relative flex min-h-0 flex-1 flex-col">
      <section
        ref={box}
        // oxlint-disable-next-line jsx-a11y/no-noninteractive-tabindex -- with keys it is scrolled, too
        tabIndex={0}
        aria-label={m.space_log_output()}
        className="min-h-0 flex-1 overflow-y-auto overscroll-contain px-4 py-3 outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset"
        onScroll={({ currentTarget: el }) => {
          const atEnd = el.scrollHeight - el.scrollTop - el.clientHeight < near
          if (!atEnd) setHeld((was) => was ?? text)
          else if (held !== undefined) setHeld(undefined)
        }}
      >
        <pre className="code wrap-anywhere whitespace-pre-wrap">{plain(shown)}</pre>
      </section>
      {held !== undefined && held !== text && (
        <Button
          variant="outline"
          size="sm"
          className="absolute right-4 bottom-3 bg-background max-md:h-11 pointer-coarse:h-11"
          onClick={() => setHeld(undefined)}
        >
          <ArrowDown />
          {m.step_newest()}
        </Button>
      )}
    </div>
  )
}

/** A picture that it looked at, as large as there is room, the way to the others of the
 * turn, and what it made of it. */
function Looked({
  step,
  steps,
  all,
  picture,
  place,
  choose,
  className,
}: {
  step: CodingStep
  steps: CodingStep[]
  all: Shown[]
  picture?: string
  place: Room
  choose: Listed["choose"]
  className: string
}) {
  const [large, setLarge] = useState(false)
  const key = keyOf(step)
  const mine = all.findIndex((one) => keyOf(one.step) === key)
  const at = Math.max(
    mine,
    all.findIndex((one) => one.file.id === picture && keyOf(one.step) === key),
  )
  const shown = all[at]
  const box = useRef<HTMLDivElement>(null)
  const id = shown?.file.id
  useLayoutEffect(() => {
    if (id) box.current?.scrollTo({ top: 0 })
  }, [id])
  if (!shown) return null
  const { file } = shown
  const go = (to: number) => choose(all[to]!.step, all[to]!.file.id)
  const after = steps
    .slice(steps.findIndex((s) => keyOf(s) === key) + 1)
    .find((s) => s.kind === Kind.WORDS || s.kind === Kind.THOUGHT)
  return (
    <div ref={box} className={cn(className, "grid content-start gap-3")}>
      <div className="flex min-w-0 items-center gap-1">
        {/* A file that it read is named over it already. */}
        <code className="code min-w-0 flex-1 truncate">{step.kind !== Kind.LOOK && file.name}</code>
        {all.length > 1 && (
          <>
            <span className="label text-muted-foreground tabular-nums">
              {m.files_of({ at: at + 1, count: all.length })}
            </span>
            <Button
              variant="ghost"
              size="icon"
              aria-label={m.files_before()}
              disabled={at === 0}
              className="max-md:size-11 pointer-coarse:size-11"
              onClick={() => go(at - 1)}
            >
              <ChevronLeft />
            </Button>
            <Button
              variant="ghost"
              size="icon"
              aria-label={m.files_after()}
              disabled={at === all.length - 1}
              className="max-md:size-11 pointer-coarse:size-11"
              onClick={() => go(at + 1)}
            >
              <ChevronRight />
            </Button>
          </>
        )}
      </div>
      <button
        type="button"
        aria-label={m.files_open({ name: file.name })}
        onClick={() => setLarge(true)}
        className="justify-self-start border outline-none cursor-zoom-in focus-visible:ring-3 focus-visible:ring-ring"
      >
        <img
          key={file.id}
          src={pictureOf(file, true)}
          alt=""
          width={file.width}
          height={file.height}
          className="h-auto max-h-[65dvh] w-auto max-w-full bg-muted object-contain"
        />
      </button>
      {after && (
        <div className="grid grid-cols-[minmax(0,1fr)] gap-1">
          <h4 className="label text-muted-foreground">
            {after.kind === Kind.WORDS ? m.step_said_after() : m.step_thought_after()}
          </h4>
          <Whole key={keyOf(after)} step={after} room={place} />
        </div>
      )}
      {step.kind === Kind.TOOL && <Whole step={step} room={place} />}
      {large && (
        <Large
          pictures={all.map((one) => one.file)}
          at={at}
          show={(to) => (to === undefined ? setLarge(false) : go(to))}
        />
      )}
    </div>
  )
}
