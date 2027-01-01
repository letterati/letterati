import { timestampMs } from "@bufbuild/protobuf/wkt"
import { cn } from "cn"
import { ChevronRight } from "lucide-react"
import {
  createContext,
  type ReactNode,
  useContext,
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from "react"
import { createPortal } from "react-dom"

import type { Of } from "@/aside-steps"
import { Bar, Content, Say, Until, useOn, useQuoting, useUnseen } from "@/aside-work"
import { look, toggled, useView } from "@/lib/aside"
import { legible } from "@/lib/bytes"
import { byDirectory, permissions, rowsOf } from "@/lib/diff"
import { last, within } from "@/lib/path"
import { plain } from "@/lib/plain"
import { type EditedIn, editsOf, type StepAt } from "@/lib/steps"
import { useStep, useSteps } from "@/lib/turns"
import type { Turns } from "@/lib/weave"
import { when } from "@/lib/when"
import {
  type Change,
  type EditedFile,
  type StepPlace,
  useChanges,
  useDiff,
  useEdits,
  useFile,
} from "@/lib/workplace"
import { m } from "@/paraglide/messages"
import { Rows } from "@/rows"
import { Lines, Sentence } from "@/turn"
import { CodingFile_Kind as Did, type CodingStep } from "@rpc/letterati/v1/coding_agents_pb"
import { ChangedFile_Kind as Kind } from "@rpc/letterati/v1/workplace_pb"
import { Button } from "@/ui/button"
import { ToggleGroup, ToggleGroupItem } from "@/ui/toggle-group"

/** Where the list and what is chosen in it fit beside each other, in pixels. */
const two = 800

/** The place beside the list, where there is one, and whose change is there. */
const Besides = createContext<{ place: HTMLElement | null; picked?: string } | undefined>(undefined)

/** What changed in a tree since it left the default branch, or where there is no
 * repository, what the coding agent edited; or only what it edited in one turn. */
export function Changes({
  shown,
  turns,
  steps,
}: {
  shown: boolean
  turns?: Turns
  /** Of the coding agent, where there is or was one. */
  steps?: Of
}) {
  const { room } = useOn()
  const { one, turn } = useView(room)
  const turnId = turn ?? turns?.turns.at(-1)?.id
  const turned = one && !!steps && !!turnId
  return (
    <>
      {steps && turnId && (
        <div className="shrink-0 border-b px-3 py-1.5">
          <ToggleGroup
            aria-label={m.work_which()}
            variant="outline"
            size="sm"
            spacing={0}
            value={[turned ? "turn" : "all"]}
            onValueChange={([to]) => to && look(room, { one: to === "turn", picked: undefined })}
          >
            <ToggleGroupItem value="turn" className="max-md:h-11 pointer-coarse:h-11">
              {m.work_turn()}
            </ToggleGroupItem>
            <ToggleGroupItem value="all" className="max-md:h-11 pointer-coarse:h-11">
              {m.work_all()}
            </ToggleGroupItem>
          </ToggleGroup>
        </div>
      )}
      {turned ? (
        <OfTurn key={turnId} turnId={turnId} turns={turns} steps={steps} shown={shown} />
      ) : (
        <All shown={shown} />
      )}
    </>
  )
}

/** The list, and beside it what is chosen in it, or the first there is. Where there is no
 * room for that, each opens below its line. */
function Listed({ marks, children }: { marks: string[]; children: ReactNode }) {
  const { room } = useOn()
  const { picked } = useView(room)
  const box = useRef<HTMLDivElement>(null)
  const [wide, setWide] = useState(false)
  const [place, setPlace] = useState<HTMLElement | null>(null)
  useLayoutEffect(() => {
    const el = box.current!
    const measure = () => setWide(el.clientWidth >= two)
    measure()
    const seen = new ResizeObserver(measure)
    seen.observe(el)
    return () => seen.disconnect()
  }, [])
  const now = picked !== undefined && marks.includes(picked) ? picked : marks[0]
  const besides = useMemo(() => (wide ? { place, picked: now } : undefined), [wide, place, now])
  const scrolls = "min-h-0 overflow-y-auto overscroll-contain"
  return (
    <div
      ref={box}
      className={cn(
        "grid min-h-0 flex-1 grid-rows-[minmax(0,1fr)]",
        wide ? "grid-cols-[19rem_minmax(0,1fr)]" : "grid-cols-[minmax(0,1fr)]",
      )}
    >
      <div className={cn(scrolls, "relative")}>
        <Besides value={besides}>{children}</Besides>
      </div>
      {wide && <div key={now} ref={setPlace} className={cn(scrolls, "border-l")} />}
    </div>
  )
}

/** What the coding agent edited in one turn with its tools, each file once. */
function OfTurn({
  turnId,
  turns,
  steps: { revision, place },
  shown,
}: {
  turnId: string
  turns?: Turns
  steps: Of
  shown: boolean
}) {
  const turn = turns?.turns.find((t) => t.id === turnId)
  const { steps, error, retry } = useSteps({ id: turnId }, revision(turn), shown)
  const files = useMemo(() => editsOf(steps ?? [], place.directory), [steps, place.directory])
  const groups = useMemo(() => byDirectory(files), [files])
  if (!steps) return <Until of={{ error, refetch: retry }} />
  const sum = (of: "added" | "removed") => files.reduce((n, f) => n + f[of], 0)
  return (
    <>
      <div className="label flex min-h-10 shrink-0 items-center gap-2 border-b px-4 text-muted-foreground max-md:min-h-11">
        <span className="min-w-0 flex-1 truncate">
          {files.length > 0 ? m.turn_files({ count: files.length }) : m.work_turn_none()}
          {files.length > 0 && <Lines added={sum("added")} removed={sum("removed")} />}
        </span>
        {turn?.startedAt && (
          <span className="caption shrink-0 tabular-nums">{when(timestampMs(turn.startedAt))}</span>
        )}
      </div>
      <Listed marks={groups.flatMap((g) => g.files.map((f) => `turn\n${f.path}`))}>
        {groups.map(({ directory: at, files: some }) => (
          <Group key={at} title={plain(at) || m.work_top()} code={!!at}>
            {some.map((file) => (
              <EditedThen key={file.path} turnId={turnId} file={file} />
            ))}
          </Group>
        ))}
        {/* What a command changed is not among its edits, and nobody knows of which turn it is. */}
        {files.length > 0 && <Say className="label">{m.work_turn_only()}</Say>}
      </Listed>
    </>
  )
}

/** A file as it was edited in that turn, and each time it was. */
function EditedThen({ turnId, file }: { turnId: string; file: EditedIn }) {
  const { path, kind, added, removed, steps } = file
  return (
    <Foldable
      mark={`turn\n${path}`}
      name={plain(last(path))}
      title={plain(path)}
      about={
        <>
          {kind === Did.CREATE && <span className="text-added">{m.file_created()}</span>}
          {kind === Did.DELETE && <span className="text-removed">{m.file_deleted()}</span>}
          <span>
            <Lines added={added} removed={removed} />
          </span>
        </>
      }
    >
      {steps.map((step) => (
        <section key={step.id} className="pb-2">
          <div className="caption flex min-h-8 items-center gap-2 px-4 text-muted-foreground">
            <span className="flex-1 tabular-nums">
              {step.startedAt && when(timestampMs(step.startedAt))}
            </span>
            <ToStep of={{ turnId, stepId: step.id }} />
          </div>
          <Then step={step} names={file.names} path={path} />
        </section>
      ))}
    </Foldable>
  )
}

function Then({ step: brief, names, path }: { step: CodingStep; names: string[]; path: string }) {
  const { step, error } = useStep(brief)
  if (!step)
    return error ? (
      <p role="alert" className="ui px-4 text-stuck">
        {m.step_failed_load()}
      </p>
    ) : null
  return step.files
    .filter((f) => names.includes(f.path))
    .map((f) => <Edit key={f.path} diff={f.diff} path={path} />)
}

/** All there is. */
function All({ shown }: { shown: boolean }) {
  const { room, name, place, tree, open, directory } = useOn()
  const asked = useChanges(room, tree, shown && open)
  const { data } = asked
  const unseen = useUnseen(!!data)
  const view = useView(room)
  const groups = useMemo(() => byDirectory(data?.changes ?? []), [data])

  // One alone is what one came for.
  const only = data?.changes.length === 1 ? data.changes[0]!.path : undefined
  const begun = useRef(false)
  useEffect(() => {
    if (!data || begun.current) return
    begun.current = true
    if (only !== undefined && view.open.length === 0) look(room, { open: [`${tree}\n${only}`] })
  }, [data, only, room, tree, view.open])

  if (unseen.instead) return unseen.text
  // Another tree may be there where this one is not.
  if (!data || tree === undefined)
    return (
      <>
        <Bar />
        <Until of={asked} gone={m.work_directory_gone()} />
      </>
    )

  const { changes, against, more, edited, readAt } = data
  const sum = (of: "added" | "removed") => changes.reduce((n, c) => n + c[of], 0)
  const many = { files: m.turn_files({ count: changes.length }) }
  const say = ({ what }: { what: string }) =>
    changes.length > 0 ? m.work_against({ what, ...many }) : m.work_same_against({ what })
  return (
    <>
      <Bar readAt={readAt}>
        {!place?.repository ? (
          <code className="code">{plain(directory)}</code>
        ) : (
          <>
            {against ? (
              <Sentence of={{ say, what: plain(against), code: true }} />
            ) : changes.length > 0 ? (
              m.work_uncommitted(many)
            ) : (
              m.work_same()
            )}
            {changes.length > 0 && <Lines added={sum("added")} removed={sum("removed")} />}
          </>
        )}
      </Bar>
      {unseen.text}
      {asked.error && !unseen.text && <Until of={asked} />}
      <Listed
        marks={[
          ...groups.flatMap((g) => g.files.map((f) => `${tree}\n${f.path}`)),
          ...edited.map((f) => `edited\n${f.path}`),
        ]}
      >
        {more && <Say>{m.work_more()}</Say>}
        {groups.map(({ directory: at, files }) => (
          <Group key={at} title={plain(legible(at)) || m.work_top()} code={!!at}>
            {files.map((change) => (
              <Changed
                key={change.path}
                tree={tree}
                change={change}
                shown={shown && open}
                mark={`${tree}\n${change.path}`}
              />
            ))}
          </Group>
        ))}
        {edited.length > 0 &&
          (place?.repository ? (
            <Group title={m.work_others({ name })}>
              <Others edited={edited} shown={shown && open} />
            </Group>
          ) : (
            <Others edited={edited} shown={shown && open} />
          ))}
        {!place?.repository && edited.length === 0 && <Say>{m.work_no_edits({ name })}</Say>}
      </Listed>
    </>
  )
}

const Group = ({
  title,
  code = false,
  children,
}: {
  title: string
  /** It is the name of a directory. */
  code?: boolean
  children: ReactNode
}) => {
  const id = useId()
  return (
    <section aria-labelledby={id} className="border-b last:border-b-0">
      <h3 id={id} className="label truncate px-4 pt-3 pb-1 text-muted-foreground">
        {code ? <code className="code">{title}</code> : title}
      </h3>
      {children}
    </section>
  )
}

/** The line of a file, which opens what stands below it, or beside the list. */
function Foldable({
  mark,
  name,
  title,
  about,
  children,
}: {
  /** What it is remembered by while it is open. */
  mark: string
  name: ReactNode
  title: string
  about: ReactNode
  children: ReactNode
}) {
  const { room } = useOn()
  const open = useView(room).open.includes(mark)
  const besides = useContext(Besides)
  if (besides) {
    const chosen = besides.picked === mark
    return (
      <div>
        <h4>
          <button
            type="button"
            aria-current={chosen || undefined}
            title={title}
            onClick={() => look(room, { picked: mark })}
            className="flex min-h-9 w-full items-center gap-2 px-4 text-left outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset aria-[current]:bg-accent pointer-coarse:min-h-11"
          >
            <code className="code min-w-0 flex-1 truncate">{name}</code>
            <span className="label flex shrink-0 gap-x-2 text-muted-foreground tabular-nums">
              {about}
            </span>
          </button>
        </h4>
        {chosen &&
          besides.place &&
          createPortal(
            <>
              <h4 className="flex min-h-10 items-center gap-3 border-b px-4 py-1.5">
                <code className="code min-w-0 flex-1 wrap-anywhere">{title}</code>
                <span className="label flex shrink-0 gap-x-2 text-muted-foreground tabular-nums">
                  {about}
                </span>
              </h4>
              {children}
            </>,
            besides.place,
          )}
      </div>
    )
  }
  return (
    <div>
      <h4 className="sticky top-0 z-1 bg-background">
        <button
          type="button"
          aria-expanded={open}
          title={title}
          onClick={() => look(room, (now) => ({ open: toggled(now.open, mark) }))}
          className="flex min-h-9 w-full items-center gap-2 px-3 text-left outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset max-md:min-h-11 pointer-coarse:min-h-11"
        >
          <ChevronRight
            className={cn("size-4 shrink-0 text-muted-foreground", open && "rotate-90")}
          />
          <code className="code min-w-0 flex-1 truncate">{name}</code>
          <span className="label flex shrink-0 gap-x-2 text-muted-foreground tabular-nums">
            {about}
          </span>
        </button>
      </h4>
      {open && <div className="pb-2">{children}</div>}
    </div>
  )
}

/** How it is shown, and where it was done. */
function Choices({
  mark,
  toggles,
  step,
}: {
  mark: string
  /** There is a whole file to see. */
  toggles: boolean
  step?: StepPlace
}) {
  const { room } = useOn()
  const whole = useView(room).whole.includes(mark)
  if (!toggles && !step) return null
  return (
    <div className="flex flex-wrap items-center gap-2 px-3 py-1.5">
      {toggles && (
        <ToggleGroup
          aria-label={m.work_shows()}
          variant="outline"
          size="sm"
          spacing={0}
          value={[whole ? "whole" : "diff"]}
          onValueChange={([to]) =>
            to &&
            (to === "whole") !== whole &&
            look(room, (now) => ({ whole: toggled(now.whole, mark) }))
          }
        >
          <ToggleGroupItem value="diff" className="max-md:h-11 pointer-coarse:h-11">
            {m.work_diff()}
          </ToggleGroupItem>
          <ToggleGroupItem value="whole" className="max-md:h-11 pointer-coarse:h-11">
            {m.work_whole()}
          </ToggleGroupItem>
        </ToggleGroup>
      )}
      {step && <ToStep of={step} />}
    </div>
  )
}

function ToStep({ of }: { of: StepAt }) {
  const { toStep } = useOn()
  return (
    <Button
      variant="ghost"
      size="sm"
      className="-mr-2 ml-auto text-muted-foreground max-md:h-11 pointer-coarse:h-11"
      onClick={() => toStep(of)}
    >
      {m.work_to_step()}
    </Button>
  )
}

function Changed({
  tree,
  change,
  mark,
  shown,
}: {
  tree: string
  change: Change
  mark: string
  shown: boolean
}) {
  const { room } = useOn()
  const { path, from, kind, added, removed, binary, oldMode, newMode, step } = change
  const whole = useView(room).whole.includes(mark)
  const gone = kind === Kind.DELETE
  const mode =
    oldMode && newMode && permissions(oldMode) !== permissions(newMode)
      ? { from: permissions(oldMode), to: permissions(newMode) }
      : undefined
  const lines = added + removed > 0
  const name = plain(legible(last(path)))
  return (
    <Foldable
      mark={mark}
      title={plain(legible(path))}
      name={name}
      about={
        <>
          {kind === Kind.ADD && <span className="text-added">{m.file_created()}</span>}
          {gone && <span className="text-removed">{m.file_deleted()}</span>}
          {kind === Kind.RENAME && <span>{m.work_renamed()}</span>}
          {kind === Kind.CHANGE && !lines && mode && <span>{`${mode.from} → ${mode.to}`}</span>}
          {lines && (
            <span>
              <Lines added={added} removed={removed} />
            </span>
          )}
        </>
      }
    >
      <Choices mark={mark} toggles={!gone && !binary} step={step} />
      {from && <Say className="label py-1">{m.file_moved({ from: plain(legible(from)) })}</Say>}
      {mode && <Say className="label py-1">{m.work_mode(mode)}</Say>}
      {binary && gone ? (
        <Say>{m.work_binary()}</Say>
      ) : binary || (whole && !gone) ? (
        <Whole tree={tree} path={path} name={name} shown={shown} />
      ) : lines ? (
        <Difference tree={tree} change={change} shown={shown} />
      ) : (
        <Say>{kind === Kind.ADD ? m.work_empty() : m.work_unchanged()}</Say>
      )}
    </Foldable>
  )
}

function Difference({ tree, change, shown }: { tree: string; change: Change; shown: boolean }) {
  const { room } = useOn()
  const asked = useDiff(room, tree, change, shown)
  const quote = useQuoting(tree, change.path)
  const diff = asked.data?.diff
  const rows = useMemo(() => rowsOf(diff ?? ""), [diff])
  if (!asked.data) return <Until of={asked} />
  return (
    <>
      {asked.data.more && <Say className="pb-0">{m.work_diff_cut()}</Say>}
      {rows.length > 0 ? (
        <Rows rows={rows} path={change.path} quote={quote} />
      ) : (
        <Say>{m.work_unchanged()}</Say>
      )}
    </>
  )
}

/** All of the file as it is now. One the coding agent named is wherever it is. */
function Whole({
  tree,
  path,
  name,
  edited = false,
  shown,
}: {
  tree: string
  path: string
  name: string
  edited?: boolean
  shown: boolean
}) {
  const { room } = useOn()
  const asked = useFile(room, { tree, path, edited }, shown)
  const quote = useQuoting(edited ? "" : tree, path)
  if (!asked.data) return <Until of={asked} />
  return <Content of={asked.data} name={name} quote={quote} />
}

const Others = ({ edited, shown }: { edited: EditedFile[]; shown: boolean }) =>
  edited.map((file) => <Edited key={file.path} file={file} shown={shown} />)

/** A file that the coding agent changed with its tools, and each time it did. */
function Edited({
  file: { path, kind, edits, step },
  shown,
}: {
  file: EditedFile
  shown: boolean
}) {
  const { room, directory } = useOn()
  const mark = `edited\n${path}`
  const whole = useView(room).whole.includes(mark)
  const name = plain(within(directory, path))
  return (
    <Foldable
      mark={mark}
      name={name}
      title={plain(path)}
      about={
        <>
          {kind === Did.CREATE && <span className="text-added">{m.file_created()}</span>}
          {kind === Did.DELETE && <span className="text-removed">{m.file_deleted()}</span>}
          {edits > 1 && <span>{m.work_edits({ count: edits })}</span>}
        </>
      }
    >
      <Choices mark={mark} toggles={kind !== Did.DELETE} step={step} />
      {whole && kind !== Did.DELETE ? (
        <Whole tree="" path={path} name={name} edited shown={shown} />
      ) : (
        <Edits path={path} shown={shown} />
      )}
    </Foldable>
  )
}

function Edits({ path, shown }: { path: string; shown: boolean }) {
  const { room } = useOn()
  const asked = useEdits(room, path, shown)
  if (!asked.data) return <Until of={asked} />
  const { edits, more } = asked.data
  return (
    <>
      {more && <Say className="pb-0">{m.work_edits_more()}</Say>}
      {edits.map(({ at, step, file }, i) => (
        // oxlint-disable-next-line react/no-array-index-key -- an edit is known by its place
        <section key={i} className="pb-2">
          <div className="caption flex min-h-8 items-center gap-2 px-4 text-muted-foreground">
            <span className="flex-1 tabular-nums">{at && when(timestampMs(at))}</span>
            {/* The last one stands above already. */}
            {edits.length > 1 && step && i < edits.length - 1 && <ToStep of={step} />}
          </div>
          <Edit diff={file?.diff ?? ""} path={path} />
        </section>
      ))}
    </>
  )
}

/** Its numbers are those of the file as it was then, so none of them quotes. */
function Edit({ diff, path }: { diff: string; path: string }) {
  const rows = useMemo(() => rowsOf(diff), [diff])
  return rows.length > 0 ? <Rows rows={rows} path={path} /> : <Say>{m.file_no_diff()}</Say>
}
