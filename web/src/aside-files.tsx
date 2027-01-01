import { cn } from "cn"
import {
  ArrowLeft,
  ChevronRight,
  Eye,
  File as Icon,
  Folder,
  Maximize2,
  RefreshCw,
} from "lucide-react"
import { useEffect, useMemo, useRef, useState } from "react"

import {
  Bar,
  Content,
  Failed,
  ReadAt,
  Say,
  Tool,
  Until,
  useOn,
  useQuoting,
  useUnseen,
} from "@/aside-work"
import { found, look, toggled, useView } from "@/lib/aside"
import { legible } from "@/lib/bytes"
import { last, short } from "@/lib/path"
import { plain } from "@/lib/plain"
import { Kind, readAgain, useChanges, useDirectory, useFile } from "@/lib/workplace"
import { m } from "@/paraglide/messages"
import { Path } from "@/quoted"
import { ChangedFile_Kind as Did } from "@rpc/letterati/v1/workplace_pb"
import { Button } from "@/ui/button"

/** What changed in a tree, by the path: the files, and the directories they are in. */
type Marks = ReadonlyMap<string, Did | "within">

/** What is in a tree, only to be looked at. */
export function Files({ shown }: { shown: boolean }) {
  const { room, place, tree, open, directory } = useOn()
  const { file, ignored, sought } = useView(room)
  const live = shown && open
  const changes = useChanges(room, place?.repository ? tree : undefined, live).data?.changes
  const marks = useMemo<Marks>(() => {
    const all = new Map<string, Did | "within">()
    for (const { path, kind } of changes ?? []) {
      all.set(path, kind)
      for (let at = path.lastIndexOf("/"); at > 0; at = path.lastIndexOf("/", at - 1))
        all.set(path.slice(0, at), "within")
    }
    return all
  }, [changes])
  // What a message names waits until it is known which trees there are.
  useEffect(() => {
    if (sought && place)
      look(
        room,
        found(
          sought,
          place.trees.map((one) => one.path),
        ),
      )
  }, [room, sought, place])
  const unseen = useUnseen(!!place)
  const list = useRef<HTMLDivElement>(null)
  // Whoever goes back is where they were.
  const from = useRef<string>(undefined)
  useEffect(() => {
    if (file !== undefined) from.current = file
    else if (from.current !== undefined) {
      const row = [...(list.current?.querySelectorAll<HTMLElement>("[data-path]") ?? [])]
      row.find((r) => r.dataset.path === from.current)?.focus({ preventScroll: true })
      from.current = undefined
    }
  }, [file])

  if (unseen.instead || tree === undefined) return unseen.text
  return (
    <>
      <div ref={list} hidden={file !== undefined} className="flex min-h-0 flex-1 flex-col">
        <Bar
          tools={
            place?.repository && (
              <Tool
                label={m.work_ignored()}
                pressed={ignored}
                onClick={() => look(room, { ignored: !ignored })}
              >
                <Eye />
              </Tool>
            )
          }
        >
          <Path className="code block">
            {short(tree === place?.trees[0]?.path ? directory : legible(tree))}
          </Path>
        </Bar>
        {unseen.text}
        <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain py-1.5">
          <Directory
            tree={tree}
            path=""
            depth={0}
            marks={marks}
            shown={live && file === undefined}
          />
        </div>
      </div>
      {file !== undefined && unseen.text}
      {file !== undefined && (
        <OneFile key={`${tree}\n${file}`} tree={tree} path={file} shown={live} />
      )}
    </>
  )
}

const row =
  "flex min-h-8 w-full items-center gap-2 pr-4 text-left max-md:min-h-11 pointer-coarse:min-h-11"
const pressed =
  "outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset"

function Directory({
  tree,
  path,
  depth,
  marks,
  shown,
}: {
  tree: string
  path: string
  depth: number
  marks: Marks
  shown: boolean
}) {
  const { room } = useOn()
  const { directories, ignored } = useView(room)
  const asked = useDirectory(room, tree, path, ignored, shown)
  const { data, error } = asked
  // As deep as the names of the files are.
  const style = { paddingLeft: 12 + depth * 18 }
  if (!data)
    return error ? (
      <Failed error={error} gone={m.work_directory_gone()} again={() => void asked.refetch()} />
    ) : depth > 0 ? null : (
      <Until of={asked} />
    )
  return (
    <ul>
      {data.files.map(({ name, kind, target, ignored: left }) => {
        const here = path ? `${path}/${name}` : name
        const shownAs = plain(legible(name))
        const mark = marks.get(here)
        const type = cn("code min-w-0 truncate", left && "text-muted-foreground")
        if (kind === Kind.DIRECTORY) {
          const key = `${tree}\n${here}`
          const open = directories.includes(key)
          return (
            <li key={name}>
              <button
                type="button"
                aria-expanded={open}
                onClick={() =>
                  look(room, (now) => ({ directories: toggled(now.directories, key) }))
                }
                style={style}
                className={cn(row, pressed)}
              >
                <ChevronRight
                  className={cn("size-4 shrink-0 text-muted-foreground", open && "rotate-90")}
                />
                <Folder className="size-4 shrink-0 text-muted-foreground" />
                <code className={cn(type, "flex-1")}>{shownAs}</code>
                {left && <span className="sr-only">{m.work_is_ignored()}</span>}
                {mark && !open && (
                  <span className="size-1.5 shrink-0 rounded-full bg-added">
                    <span className="sr-only">{m.work_has_changes()}</span>
                  </span>
                )}
              </button>
              {open && (
                <Directory tree={tree} path={here} depth={depth + 1} marks={marks} shown={shown} />
              )}
            </li>
          )
        }
        const inside = (
          <>
            <span className="w-4 shrink-0" />
            <Icon className="size-4 shrink-0 text-muted-foreground" />
            <code className={cn(type, kind !== Kind.LINK && "flex-1")}>{shownAs}</code>
            {left && <span className="sr-only">{m.work_is_ignored()}</span>}
            {kind === Kind.LINK && (
              <code
                aria-label={m.work_link({ target: plain(target) })}
                className="code min-w-0 flex-1 truncate text-muted-foreground"
              >
                → {plain(target)}
              </code>
            )}
            {mark && mark !== "within" && (
              <span
                className={cn(
                  "caption shrink-0",
                  mark === Did.ADD ? "text-added" : "text-muted-foreground",
                )}
              >
                {mark === Did.ADD
                  ? m.file_created()
                  : mark === Did.RENAME
                    ? m.work_renamed()
                    : m.work_changed()}
              </span>
            )}
          </>
        )
        return (
          <li key={name}>
            {kind === Kind.FILE ? (
              <button
                type="button"
                data-path={here}
                onClick={() => look(room, { file: here, line: undefined })}
                style={style}
                className={cn(row, pressed)}
              >
                {inside}
              </button>
            ) : (
              // Where a link leads, nothing is shown.
              <div style={style} className={cn(row, "text-muted-foreground")}>
                {inside}
              </div>
            )}
          </li>
        )
      })}
      {data.files.length === 0 && (
        <li style={style}>
          <Say className="px-0 py-1.5 pl-6">{m.work_directory_empty()}</Say>
        </li>
      )}
      {data.more && (
        <li>
          <Say className="py-1.5">{m.work_files_more()}</Say>
        </li>
      )}
    </ul>
  )
}

function OneFile({ tree, path, shown }: { tree: string; path: string; shown: boolean }) {
  const { room } = useOn()
  const { line } = useView(room)
  // Only what the coding agent edited can be seen outside the trees.
  const edited = /^(\.\.)?\//.test(path)
  const asked = useFile(room, { tree, path, edited }, shown)
  const { data, error } = asked
  const quote = useQuoting(edited ? "" : tree, path)
  const back = useRef<HTMLButtonElement>(null)
  useEffect(() => back.current?.focus({ preventScroll: true }), [])
  /** The page that runs: as it was when somebody asked for that. */
  const [runs, setRuns] = useState<string>()
  // It is not to go on where nobody sees it.
  if (!shown && runs !== undefined) setRuns(undefined)
  const screen = useRef<HTMLDivElement>(null)
  const name = plain(legible(last(path)))
  const text = data?.content.case === "text" && !data.more ? data.content.value : undefined
  const page = /\.html?$/i.test(path) && !!text

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="label flex min-h-10 shrink-0 items-center gap-2 border-b px-2 text-muted-foreground max-md:min-h-11">
        <Button
          ref={back}
          variant="ghost"
          size="icon-sm"
          aria-label={m.work_back()}
          className="max-md:size-11 pointer-coarse:size-11"
          onClick={() => look(room, { file: undefined })}
        >
          <ArrowLeft />
        </Button>
        <h3 className="flex min-w-0 flex-1 text-foreground">
          <Path className="code">{legible(path)}</Path>
        </h3>
        {data?.readAt && <ReadAt at={data.readAt} />}
        <Again room={room} />
      </div>
      {page && (
        <div className="flex shrink-0 items-center gap-2 border-b px-3 py-1.5">
          <Button
            variant="outline"
            size="sm"
            className="max-md:h-11 pointer-coarse:h-11"
            onClick={() => setRuns(runs === undefined ? text : undefined)}
          >
            {runs === undefined ? m.work_run() : m.work_source()}
          </Button>
          {runs !== undefined && (
            <Tool label={m.work_full()} onClick={() => void screen.current?.requestFullscreen()}>
              <Maximize2 />
            </Tool>
          )}
        </div>
      )}
      {error && data && <Failed error={error} again={() => void asked.refetch()} />}
      <div
        hidden={runs !== undefined}
        className="min-h-0 flex-1 overflow-y-auto overscroll-contain"
      >
        {data ? (
          <Content of={data} name={name} quote={quote} line={shown ? line : undefined} />
        ) : (
          <Until of={asked} />
        )}
      </div>
      {runs !== undefined && (
        // Whoever wrote it had a white ground in mind.
        <div ref={screen} data-theme="day" className="min-h-0 flex-1 bg-card">
          <Page html={runs} name={name} />
        </div>
      )}
    </div>
  )
}

const Again = ({ room }: { room: string }) => (
  <Tool label={m.work_read_again()} onClick={() => void readAgain(room)}>
    <RefreshCw />
  </Tool>
)

/** A page of a stranger, shut in: `/run` is a document with an origin of its own,
 * which reaches neither this page nor anything else, and becomes what it is given. */
function Page({ html, name }: { html: string; name: string }) {
  const frame = useRef<HTMLIFrameElement>(null)
  useEffect(() => {
    function hear({ source, data }: MessageEvent) {
      const own = frame.current?.contentWindow
      // It has no origin that could be named, and is told nothing it does not have.
      if (own && source === own && data === "ready") own.postMessage(html, "*")
    }
    window.addEventListener("message", hear)
    return () => window.removeEventListener("message", hear)
  }, [html])
  return (
    <iframe
      ref={frame}
      src="/run"
      title={m.work_running({ name })}
      sandbox="allow-scripts allow-forms"
      referrerPolicy="no-referrer"
      className="block size-full border-0"
    />
  )
}
