import { type Timestamp, timestampMs } from "@bufbuild/protobuf/wkt"
import { createClient } from "@connectrpc/connect"
import { useQuery } from "@tanstack/react-query"
import { Download } from "lucide-react"

import { Content } from "@/aside-work"
import { Column, WithList } from "@/columns"
import { Group, Listed, Thing } from "@/kept"
import { transport } from "@/lib/core"
import { address, sized } from "@/lib/files"
import { locale } from "@/lib/look"
import { last } from "@/lib/path"
import { when } from "@/lib/when"
import { Article } from "@/markdown"
import { m } from "@/paraglide/messages"
import { ReadFailed } from "@/read-failed"
import { type DriveFile, DriveService } from "@rpc/letterati/v1/drive_pb"
import { buttonVariants } from "@/ui/button"

const api = createClient(DriveService, transport)

/** How much of a text is shown, and the largest picture that is, in bytes. */
const mostText = 1 << 20
const mostPicture = 32 << 20

const size = (bytes: bigint | number) => sized(Number(bytes), locale.get())

/** What an agent keeps in its Drive, to look at and not to change. */
export function AgentDrive({
  agentId,
  chosen,
}: {
  agentId: string
  /** The path of the one that is open. */
  chosen?: string
}) {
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
  const { files } = data
  // What lies at the top comes first, and then each directory with what is right in it, before
  // those within it.
  const { "": top = [], ...rest } = Object.groupBy(files, ({ path }) =>
    path.slice(0, path.lastIndexOf("/") + 1),
  )
  const directories = Object.keys(rest).toSorted((a, b) => (a < b ? -1 : 1))
  const open = files.find(({ path }) => path === chosen) ?? top[0] ?? rest[directories[0]!]?.[0]
  if (!open)
    return (
      <p className="ui text-pretty text-muted-foreground lg:px-4.5 lg:py-3.5">{m.drive_none()}</p>
    )
  const thing = (one: DriveFile) => (
    <Thing
      key={one.path}
      to={{ to: ".", search: { file: one.path } }}
      name={last(one.path)}
      note={size(one.size)}
      at={one.modifiedAt}
      chosen={one === open}
    />
  )
  return (
    <WithList
      head={
        <p className="ui text-muted-foreground tabular-nums lg:border-b lg:px-4.5 lg:py-3">
          {m.drive_total({
            count: files.length,
            size: size(files.reduce((sum, one) => sum + one.size, 0n)),
          })}
        </p>
      }
    >
      <Listed label={m.drive_title()}>
        {top.map(thing)}
        {directories.map((path) => (
          <Group key={path} title={path}>
            {rest[path]?.map(thing)}
          </Group>
        ))}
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
