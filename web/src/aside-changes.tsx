import { timestampMs } from "@bufbuild/protobuf/wkt"
import { cn } from "cn"
import { ChevronRight } from "lucide-react"
import { type ReactNode, useEffect, useId, useMemo, useRef } from "react"

import { Bar, Content, Say, Until, useOn, useQuoting, useUnseen } from "@/aside-work"
import { look, toggled, useView } from "@/lib/aside"
import { legible } from "@/lib/bytes"
import { byDirectory, permissions, rowsOf } from "@/lib/diff"
import { last, within } from "@/lib/path"
import { plain } from "@/lib/plain"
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
import { CodingFile_Kind as Did } from "@rpc/letterati/v1/coding_agents_pb"
import { ChangedFile_Kind as Kind } from "@rpc/letterati/v1/workplace_pb"
import { Button } from "@/ui/button"
import { ToggleGroup, ToggleGroupItem } from "@/ui/toggle-group"

/** What changed in a tree since it left the default branch, or where there is no
 * repository, what the coding agent edited. */
export function Changes({ shown }: { shown: boolean }) {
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
      <div className="relative min-h-0 flex-1 overflow-y-auto overscroll-contain">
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
      </div>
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

/** The line of a file, which opens what stands below it. */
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

function ToStep({ of }: { of: StepPlace }) {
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
