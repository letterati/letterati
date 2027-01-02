import { type Timestamp, timestampMs } from "@bufbuild/protobuf/wkt"
import { createClient } from "@connectrpc/connect"
import { useQuery } from "@tanstack/react-query"
import { Link } from "@tanstack/react-router"
import { cn } from "cn"
import { Download } from "lucide-react"
import { useState } from "react"

import { Content } from "@/aside-work"
import { Column, lit, ringed, WithList } from "@/columns"
import { Listed, toView } from "@/kept"
import { toggled } from "@/lib/aside"
import { transport } from "@/lib/core"
import { address, sized } from "@/lib/files"
import { locale } from "@/lib/look"
import { last } from "@/lib/path"
import { when } from "@/lib/when"
import { Article } from "@/markdown"
import { m } from "@/paraglide/messages"
import { ReadFailed } from "@/read-failed"
import { Branch, indented, Leaf, row } from "@/tree"
import { type DriveFile, DriveService } from "@rpc/letterati/v1/drive_pb"
import { buttonVariants } from "@/ui/button"

const api = createClient(DriveService, transport)

/** How much of a text is shown, and the largest picture that is, in bytes. */
const mostText = 1 << 20
const mostPicture = 32 << 20

const size = (bytes: bigint | number) => sized(Number(bytes), locale.get())

/** What an agent keeps in its Drive, to look at and not to change. */
export function AgentDrive({ agentId, chosen }: { agentId: string; chosen?: string }) {
  const { data, error, refetch } = useQuery({
    queryKey: ["drive", agentId],
    queryFn: ({ signal }) => api.listDriveFiles({ agentId }, { signal }),
  })
  if (!data)
    return (
      error && (
        <div className="lg:p-4.5">
          <ReadFailed again={refetch} />
        </div>
      )
    )
  const [first] = data.files
  return first ? (
    <Kept
      files={[first, ...data.files.slice(1)]}
      outside={new Map(data.outside.map(({ name, of }) => [name, of]))}
      chosen={chosen}
    />
  ) : (
    <p className="ui text-pretty text-muted-foreground lg:px-4.5 lg:py-3.5">{m.drive_none()}</p>
  )
}

const sum = (files: DriveFile[]) => size(files.reduce((all, one) => all + one.size, 0n))

function Kept({
  files,
  outside,
  chosen,
}: {
  files: [DriveFile, ...DriveFile[]]
  /** Whom or what the directories of private chats and groups are for. */
  outside: Map<string, string>
  /** The path of the one that is open. */
  chosen?: string
}) {
  const latest = files.reduce((a, b) =>
    a.modifiedAt && b.modifiedAt && timestampMs(b.modifiedAt) > timestampMs(a.modifiedAt) ? b : a,
  )
  // Where nobody said which, it is what was written last, and stays that one while it is read.
  const [instead] = useState(latest.path)
  const open = files.find(({ path }) => path === (chosen ?? instead)) ?? latest
  const [directories, setDirectories] = useState(() => above(open))
  return (
    <WithList
      head={
        <p className="ui text-muted-foreground tabular-nums lg:border-b lg:px-4.5 lg:py-3">
          {m.drive_total({ count: files.length, size: sum(files) })}
        </p>
      }
    >
      <Listed label={m.drive_title()}>
        <div className="py-1.5">
          <Directory
            files={files}
            path=""
            outside={outside}
            open={open}
            directories={directories}
            toggle={(one) => setDirectories((now) => toggled(now, one))}
          />
        </div>
      </Listed>
      <Column
        key={open.fileId}
        place={2}
        label={open.path}
        className="max-lg:border max-lg:bg-card"
        head={<Heading file={open} />}
      >
        <Within file={open} />
      </Column>
    </WithList>
  )
}

/** The directories that a file is in, each with a slash at its end. */
const above = ({ path }: DriveFile) =>
  [...path.matchAll(/\//g)].map(({ index }) => path.slice(0, index + 1))

/** What is in one of them, with the directories first. */
function Directory({
  files,
  path,
  outside,
  ...rest
}: {
  /** All that is below it. */
  files: DriveFile[]
  path: string
  /** At the top, what those are called that have an id for a name. */
  outside?: Map<string, string>
  open: DriveFile
  /** Those that are open. */
  directories: string[]
  toggle(path: string): void
}) {
  const { open, directories, toggle } = rest
  const depth = path.split("/").length - 1
  const { compare } = new Intl.Collator(locale.get(), { numeric: true })
  const right = Map.groupBy(files, (one) => one.path.slice(path.length).split("/")[0]!)
  const called = (name: string) => outside?.get(name) ?? name
  const names = [...right.keys()].toSorted((a, b) => compare(called(a), called(b)))
  // No file is called as a directory beside it is.
  const isFile = (name: string) => right.get(name)![0]!.path === path + name
  return (
    <ul>
      {names
        .filter((name) => !isFile(name))
        .map((name) => {
          const here = `${path}${name}/`
          const below = right.get(name)!
          return (
            <li key={name}>
              <Branch
                depth={depth}
                open={directories.includes(here)}
                data-line={here}
                onClick={() => toggle(here)}
                className={cn("ui", ringed, lit(false))}
              >
                <Named name={called(name)} id={outside?.has(name) && name} size={sum(below)} />
              </Branch>
              {directories.includes(here) && <Directory files={below} path={here} {...rest} />}
            </li>
          )
        })}
      {names.filter(isFile).map((name) => (
        <li key={name}>
          <One file={right.get(name)![0]!} depth={depth} chosen={path + name === open.path} />
        </li>
      ))}
    </ul>
  )
}

const Named = ({ name, id, size: bytes }: { name: string; id?: string | false; size: string }) => (
  <>
    <span className="flex min-w-0 flex-1 items-baseline gap-2">
      <span className="truncate">{name}</span>
      {/* Where both have no room, it is the id that is cut. */}
      {id && <span className="label shrink-9999 truncate text-muted-foreground">{id}</span>}
    </span>
    <span className="label shrink-0 text-muted-foreground tabular-nums">{bytes}</span>
  </>
)

function One({ file, depth, chosen }: { file: DriveFile; depth: number; chosen: boolean }) {
  // Later on the tree stays where it is.
  const [sought] = useState(chosen)
  return (
    <Link
      to="."
      search={{ file: file.path }}
      replace
      resetScroll={false}
      ref={sought ? toView : undefined}
      data-line={file.path}
      aria-current={chosen || undefined}
      style={indented(depth)}
      className={cn(row, "ui", ringed, lit(chosen))}
    >
      <Leaf>
        <Named name={last(file.path)} size={size(file.size)} />
      </Leaf>
    </Link>
  )
}

const Heading = ({ file: { path, fileId, modifiedAt, size: bytes } }: { file: DriveFile }) => (
  <div className="flex min-h-13 items-center justify-between gap-x-4 max-lg:pb-3 lg:px-4.5 lg:py-2">
    <div className="flex min-w-0 flex-wrap items-baseline gap-x-4 gap-y-0.5">
      <h2 className="ui-strong wrap-anywhere">{path}</h2>
      <p className="label flex min-w-0 flex-wrap gap-x-3 text-muted-foreground tabular-nums">
        <span>{size(bytes)}</span>
        <Changed at={modifiedAt} />
      </p>
    </div>
    <a
      href={address({ id: fileId }, "?download")}
      download
      aria-label={m.files_download({ name: path })}
      className={buttonVariants({ variant: "ghost", size: "icon" })}
    >
      <Download />
    </a>
  </div>
)

const Changed = ({ at }: { at?: Timestamp }) =>
  at && <span>{m.drive_modified({ when: when(timestampMs(at)) })}</span>

/** What is in a file, as the page that shows those of a Space has it. */
async function read({ fileId, type, size: bytes }: DriveFile, signal: AbortSignal) {
  const of = { size: bytes, more: false }
  const picture = ["image/png", "image/jpeg", "image/gif", "image/webp"].includes(type)
  const nothing = { ...of, type: picture ? type : "", content: { case: undefined } } as const
  if (!(picture ? bytes <= mostPicture : type.startsWith("text/"))) return nothing
  const answer = await fetch(address({ id: fileId }), {
    signal,
    headers: picture || bytes === 0n ? {} : { Range: `bytes=0-${mostText - 1}` },
  })
  if (!answer.ok) throw new Error(`${answer.status}`)
  const value = new Uint8Array(await answer.arrayBuffer())
  if (picture) return { ...of, type, content: { case: "picture", value } } as const
  try {
    const more = bytes > value.length
    // The last character may go on behind what was fetched.
    const text = new TextDecoder("utf-8", { fatal: true }).decode(value, { stream: more })
    return { ...of, type, more, content: { case: "text", value: text } } as const
  } catch {
    return nothing
  }
}

/** It never changes, so it is read once. */
function Within({ file }: { file: DriveFile }) {
  const { data, error, refetch } = useQuery({
    queryKey: ["drive", "content", file.fileId],
    queryFn: ({ signal }) => read(file, signal),
    staleTime: Infinity,
    gcTime: 0,
  })
  if (!data) return error && <ReadFailed className="px-4.5 py-3.5" again={refetch} />
  const { content, more } = data
  if (content.case === "text" && content.value && !more && /\.(md|markdown)$/i.test(file.path))
    return (
      <div className="px-4.5 py-3.5">
        <Article>{content.value}</Article>
      </div>
    )
  return <Content of={data} name={last(file.path)} />
}
