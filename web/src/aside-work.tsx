import { timestampMs, type Timestamp } from "@bufbuild/protobuf/wkt"
import { useIsFetching } from "@tanstack/react-query"
import { cn } from "cn"
import { ChevronDown, GitBranch, RefreshCw } from "lucide-react"
import {
  type ComponentProps,
  createContext,
  type ReactNode,
  use,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
} from "react"

import { Large } from "@/files"
import { look, useView } from "@/lib/aside"
import { legible } from "@/lib/bytes"
import { personOf } from "@/lib/coding"
import { linesOf, type Row } from "@/lib/diff"
import { last } from "@/lib/path"
import { plain } from "@/lib/plain"
import type { Quote } from "@/lib/quote"
import { when } from "@/lib/when"
import { api } from "@/lib/spaces"
import type { StepAt } from "@/lib/steps"
import { isGone, readAgain, saidWhy, Sight, useWorkplace } from "@/lib/workplace"
import { m } from "@/paraglide/messages"
import { Path } from "@/quoted"
import { Rows } from "@/rows"
import type { Room } from "@rpc/letterati/v1/rooms_pb"
import type { ReadFileResponse } from "@rpc/letterati/v1/workplace_pb"
import { Button } from "@/ui/button"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuTrigger,
} from "@/ui/dropdown-menu"
import { Tooltip, TooltipContent, TooltipTrigger } from "@/ui/tooltip"

type Place = NonNullable<ReturnType<typeof useWorkplace>["data"]>

/** Where a room works, as far as it can be seen. */
interface At {
  room: string
  /** Of its coding agent; empty without one. */
  name: string
  space: string
  spaceId: string
  /** The directory of the room, as it is known there. */
  directory: string
  /** As it was when it could be seen last. */
  place?: Place
  /** The tree that is looked at, once that is known. */
  tree?: string
  /** What can be read now. */
  open: boolean
  /** Why nothing can be. */
  sight?: Sight
  error: unknown
}

/** Asks where that is, and which of its trees is looked at: the one that was
 * chosen, or else the one it worked in last when the pane was opened. What one is
 * reading does not change by itself. */
export function useWork({ id: room, codingAgent: coding, place: at }: Room, shown: boolean): At {
  const { data, error, isFetching } = useWorkplace(room, shown && (!!coding || !!at?.spaceId))
  const { tree: chosen } = useView(room)
  const [place, setPlace] = useState<Place>()
  const [first, setFirst] = useState<string>()
  const open = data?.sight === Sight.OPEN
  if (open && place !== data) setPlace(data)
  if (!shown && first !== undefined) setFirst(undefined)
  if (shown && open && !isFetching && first === undefined) setFirst(data.recent)
  const now = open ? data : place
  const there = (tree?: string) => now?.trees.find((t) => t.path === tree)?.path
  return {
    room,
    name: coding ? personOf(coding).name : "",
    space: at?.spaceName ?? "",
    spaceId: at?.spaceId ?? "",
    directory: at?.directory ?? "",
    place: now,
    tree: there(chosen) ?? there(first) ?? there(now?.recent) ?? now?.trees[0]?.path,
    open,
    sight: data?.sight,
    error,
  }
}

interface On extends At {
  quote(quote: Quote): void
  toStep(step: StepAt): void
}

export const Work = createContext<On>(null!)
export const useOn = () => use(Work)

/** Whoever looks at the files wants to read them, so a machine that is stopped starts for
 * it. Once it has, they are read. */
export function useStarted(shown: boolean) {
  const { room, spaceId, sight } = useOn()
  const stopped = shown && sight === Sight.STOPPED && !!spaceId
  useEffect(() => {
    // Should it fail, where it works says so.
    if (stopped) api.startSpace({ spaceId }).catch(() => {})
  }, [stopped, spaceId])
  useWorkplace(room, stopped, 2000)
}

/** Why nothing can be seen there, in place of it. What was read before stays, and
 * this stands above it, unless it is not to be seen any more. */
export function useUnseen(has: boolean): { text?: ReactNode; instead: boolean } {
  const { room, place, sight, open, error, name, space, directory } = useOn()
  if (open && !error) return { instead: false }
  if (sight === undefined)
    return {
      text: error ? <Failed error={error} again={() => void readAgain(room)} /> : <Loading />,
      instead: true,
    }
  const words = {
    [Sight.STOPPED as number]: () => m.coding_starting({ space }),
    [Sight.AWAY]: () => m.work_away({ space }),
    [Sight.GONE]: () => m.coding_no_directory({ directory: plain(directory) }),
    [Sight.SHUT]: () => (name ? m.work_shut({ name }) : m.work_shut_room({ space })),
  }[sight]
  const ends = sight === Sight.SHUT || sight === Sight.GONE
  return {
    text: words ? (
      <Say>{words()}</Say>
    ) : (
      <Failed error={error} again={() => void readAgain(room)} />
    ),
    instead: ends || !has || !place,
  }
}

/** Something to say in place of what there would be to see. */
export const Say = ({ children, className }: { children: ReactNode; className?: string }) => (
  <p className={cn("ui px-4 py-3 text-pretty wrap-anywhere text-muted-foreground", className)}>
    {children}
  </p>
)

const Loading = () => (
  <output className="ui px-4 py-3 text-muted-foreground">{m.work_loading()}</output>
)

/** Why it could not be read, and another try where that may help. */
export function Failed({
  error,
  gone = m.work_file_gone(),
  again,
}: {
  error: unknown
  /** What there is to say when it is not there any more. */
  gone?: string
  again(): void
}) {
  if (isGone(error)) return <Say>{gone}</Say>
  const why = plain(saidWhy(error))
  return (
    <div className="flex flex-wrap items-center gap-x-3 gap-y-2 px-4 py-3">
      <p role="alert" className="ui min-w-0 text-pretty wrap-anywhere text-stuck">
        {m.step_failed_load()} {why}
      </p>
      <Button
        variant="outline"
        size="sm"
        className="max-md:h-11 pointer-coarse:h-11"
        onClick={again}
      >
        {m.first_again()}
      </Button>
    </div>
  )
}

/** What a query has, or what there is to say until it has something. What failed
 * to be read anew stays as it was, and says since when. */
export const Until = ({
  of: { error, refetch },
  gone,
}: {
  of: { error: unknown; refetch(): unknown }
  gone?: string
}) => (error ? <Failed error={error} gone={gone} again={() => void refetch()} /> : <Loading />)

/** What one looks at and when it was read, and the button that reads it again. */
export function Bar({
  readAt,
  children,
  tools,
}: {
  readAt?: Timestamp
  children?: ReactNode
  tools?: ReactNode
}) {
  const { room, place, tree } = useOn()
  const reading = useIsFetching({ queryKey: ["workplace", room] }) > 0
  return (
    <div className="shrink-0 border-b">
      {place && place.trees.length > 1 && <Trees room={room} trees={place.trees} now={tree} />}
      <div className="label flex min-h-10 items-center gap-2 pr-2 pl-4 text-muted-foreground max-md:min-h-11">
        <div className="min-w-0 flex-1 truncate">{children}</div>
        {readAt && <ReadAt at={readAt} />}
        {tools}
        <Tool label={m.work_read_again()} disabled={reading} onClick={() => void readAgain(room)}>
          <RefreshCw />
        </Tool>
      </div>
    </div>
  )
}

export const ReadAt = ({ at }: { at: Timestamp }) => (
  <span className="caption shrink-0 tabular-nums">
    {m.work_read_at({ time: when(timestampMs(at)) })}
  </span>
)

/** One of the small buttons in a bar. */
export const Tool = ({
  label,
  pressed,
  disabled,
  onClick,
  children,
}: {
  label: string
  pressed?: boolean
  disabled?: boolean
  onClick(): void
  children: ReactNode
}) => (
  <Tooltip>
    <TooltipTrigger
      render={
        <Button
          variant="ghost"
          size="icon-sm"
          aria-label={label}
          aria-pressed={pressed}
          disabled={disabled}
          focusableWhenDisabled
          className="text-muted-foreground aria-pressed:bg-accent aria-pressed:text-accent-foreground max-md:size-11 pointer-coarse:size-11"
          onClick={onClick}
        />
      }
    >
      {children}
    </TooltipTrigger>
    <TooltipContent>{label}</TooltipContent>
  </Tooltip>
)

function Trees({ room, trees, now }: { room: string; trees: Place["trees"]; now?: string }) {
  const nameOf = ({ path, branch }: Place["trees"][number]) => plain(branch || legible(last(path)))
  const shown = trees.find((t) => t.path === now)
  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        render={
          <Button
            variant="ghost"
            size="sm"
            className="mx-1.5 mt-1.5 max-w-[calc(100%-0.75rem)] font-normal max-md:h-11 pointer-coarse:h-11"
          />
        }
      >
        <GitBranch className="text-muted-foreground" />
        <span className="sr-only">{m.work_tree()}</span>
        <span className="truncate">{shown && nameOf(shown)}</span>
        <ChevronDown className="size-3.5 text-muted-foreground" />
      </DropdownMenuTrigger>
      <DropdownMenuContent className="w-80 max-w-(--available-width)">
        <DropdownMenuRadioGroup
          value={now}
          onValueChange={(tree: string) => look(room, { tree, file: undefined })}
        >
          {trees.map((tree) => (
            <DropdownMenuRadioItem
              key={tree.path}
              value={tree.path}
              closeOnClick
              className="pointer-coarse:min-h-11"
            >
              <span className="grid min-w-0">
                <span className="truncate">{nameOf(tree)}</span>
                <Path className="caption text-muted-foreground">{legible(tree.path)}</Path>
              </span>
            </DropdownMenuRadioItem>
          ))}
        </DropdownMenuRadioGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

/** A long line by how it begins. */
const cut = (text: string) => {
  const all = [...text]
  return all.length > 500 ? `${all.slice(0, 500).join("")}…` : text
}

/** Quotes a line of a file. In the directory of the room its path is as the coding
 * agent has it there, and elsewhere it is whole. */
export function useQuoting(tree: string, path: string) {
  const { place, quote } = useOn()
  const main = !tree || tree === place?.trees[0]?.path
  const named = legible(main ? path : `${tree.replace(/\/$/, "")}/${path}`)
  // The lines are not drawn anew for what the pane does meanwhile.
  const now = useRef(quote)
  useEffect(() => {
    now.current = quote
  })
  return useCallback(
    ({ sign, text, at }: Row) =>
      now.current({
        path: named,
        line: at,
        text: cut(text.trim()),
        removed: sign === "-",
      }),
    [named],
  )
}

/** What is in a file, whatever it is. */
export function Content({
  of: { content, type, size, more },
  name,
  quote,
  line,
}: {
  of: Pick<ReadFileResponse, "content" | "type" | "size" | "more">
  name: string
  quote?(row: Row): void
  /** The one to go to. */
  line?: { at: number }
}) {
  const text = content.case === "text" ? content.value : undefined
  const rows = useMemo(() => (text ? linesOf(text) : []), [text])
  if (content.case === "picture") return <Picture bytes={content.value} type={type} name={name} />
  if (text === undefined) return <Say>{type ? m.work_picture_large() : m.work_no_text()}</Say>
  if (size === 0n || !text) return <Say>{m.work_empty()}</Say>
  return (
    <>
      {more && <Say className="pb-0">{m.work_cut()}</Say>}
      <Rows rows={rows} path={name} quote={quote} line={line} />
    </>
  )
}

function Picture({ bytes, type, name }: { bytes: Uint8Array; type: string; name: string }) {
  const [large, setLarge] = useState(false)
  /** The one that turned out to be none. */
  const [lost, setLost] = useState<Uint8Array>()
  if (lost === bytes) return <Say>{m.files_unseen()}</Say>
  return (
    <div className="px-4 py-3">
      <button
        type="button"
        aria-label={m.files_open({ name })}
        className="block min-h-11 min-w-11 max-w-full cursor-zoom-in bg-muted outline-none focus-visible:ring-3 focus-visible:ring-ring"
        onClick={() => setLarge(true)}
      >
        <Shot
          bytes={bytes}
          type={type}
          alt=""
          className="max-h-[60vh] max-w-full object-contain"
          onError={() => setLost(bytes)}
        />
      </button>
      {large && (
        <Large name={name} close={() => setLarge(false)}>
          <Shot
            bytes={bytes}
            type={type}
            alt={name}
            className="size-auto max-h-full max-w-full object-contain"
          />
        </Large>
      )}
    </div>
  )
}

/** A picture from what is in its file. As an <img> none of it can do anything. */
function Shot({
  bytes,
  type,
  alt,
  ...rest
}: { bytes: Uint8Array; type: string } & ComponentProps<"img">) {
  const image = useRef<HTMLImageElement>(null)
  useEffect(() => {
    const url = URL.createObjectURL(new Blob([bytes as Uint8Array<ArrayBuffer>], { type }))
    image.current!.src = url
    return () => URL.revokeObjectURL(url)
  }, [bytes, type])
  return <img ref={image} alt={alt} {...rest} />
}
