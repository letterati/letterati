import { timestampMs } from "@bufbuild/protobuf/wkt"
import { useQuery } from "@tanstack/react-query"
import { Link } from "@tanstack/react-router"
import { cn } from "cn"
import { Star, X } from "lucide-react"
import { type ReactNode, useState } from "react"

import { Fold } from "@/fold"
import { useContacts } from "@/lib/contacts"
import { inColour } from "@/lib/emoji"
import { useGroups } from "@/lib/groups"
import { platformName } from "@/lib/im"
import { changesOf, libraryOf } from "@/lib/library"
import { plain } from "@/lib/plain"
import { useRooms } from "@/lib/rooms"
import { when } from "@/lib/when"
import { OneOf } from "@/one-of"
import { Card, Part } from "@/page"
import { m } from "@/paraglide/messages"
import { ReadFailed } from "@/read-failed"
import { MessageLink } from "@/place"
import { Sticker } from "@/sticker"
import type { Agent } from "@rpc/letterati/v1/agents_pb"
import { Sticker_Format as Format } from "@rpc/letterati/v1/conversations_pb"
import {
  type CollectedSticker,
  type StickerChange,
  StickerChange_Kind as Kind,
} from "@rpc/letterati/v1/stickers_pb"
import { Button } from "@/ui/button"
import { Dialog, DialogClose, DialogContent, DialogTitle } from "@/ui/dialog"

const isEmoji = ({ file }: CollectedSticker) => !!file?.sticker?.emojiId

/** Stand for all of them, for the favourites and for those out of a Space. A platform has
 * its name. */
const everything = "all"
const favourites = "favourites"
const spaces = "spaces"

function from(platform: string) {
  return platform ? m.stickers_from({ platform: platformName(platform) }) : m.stickers_from_space()
}

/** The stickers and custom emoji that an agent collected, to look at and not to change. */
export function Library({
  agent,
  opened,
  open,
}: {
  agent: Agent
  /** The one that is looked at closely. */
  opened?: string
  open(id?: string): void
}) {
  const { data, error, refetch } = useQuery(libraryOf(agent.id))
  const [which, setWhich] = useState(everything)
  const [order, setOrder] = useState<"time" | "sent">("time")
  if (!data) return error && <ReadFailed again={refetch} />
  const { stickers: all } = data
  if (all.length === 0) return <p className="ui text-muted-foreground">{m.stickers_none()}</p>
  const found = all.filter(
    ({ favorite, platform }) =>
      which === everything || (which === favourites ? favorite : (platform || spaces) === which),
  )
  // They come with the newest first.
  const shown = order === "sent" ? found.toSorted((a, b) => b.sent - a.sent) : found
  const kept = shown.filter((s) => !s.deletedAt)
  const deleted = shown.filter((s) => s.deletedAt)
  const parts: [string, CollectedSticker[]][] = [
    [m.stickers_group(), kept.filter((s) => !isEmoji(s))],
    [m.custom_emoji(), kept.filter(isEmoji)],
  ]
  const one = all.find((s) => s.id === opened)
  return (
    <>
      <div className="-mx-2 -mb-3 flex items-center gap-1">
        <OneOf
          label={m.stickers_which()}
          value={which}
          choices={[
            [everything, m.stickers_all()],
            [favourites, m.sticker_favorite()],
            ...[...new Set(all.map((s) => s.platform))]
              .toSorted((a, b) => Number(!a) - Number(!b))
              .map((platform): [string, string] => [platform || spaces, from(platform)]),
          ]}
          choose={setWhich}
        />
        <OneOf
          label={m.stickers_order()}
          value={order}
          choices={[
            ["time", m.stickers_by_time()],
            ["sent", m.stickers_by_sent()],
          ]}
          choose={(to) => setOrder(to === "sent" ? to : "time")}
        />
      </div>
      {parts.map(
        ([title, these]) =>
          these.length > 0 && (
            <Part key={title} title={title}>
              <Grid of={these} open={open} />
            </Part>
          ),
      )}
      {shown.length === 0 && <p className="ui text-muted-foreground">{m.timeline_nothing()}</p>}
      {deleted.length > 0 && (
        <Card>
          <Fold label={m.stickers_deleted({ count: deleted.length })}>
            <div className="p-4.5">
              <Grid of={deleted} open={open} />
            </div>
          </Fold>
        </Card>
      )}
      <Dialog open={!!one} onOpenChange={(is) => !is && open()}>
        {one && <Closely of={one} agent={agent} />}
      </Dialog>
    </>
  )
}

/** One as it is, and if it cannot be shown the emoji it stands for. */
function Picture({ of, className }: { of: CollectedSticker; className: string }) {
  const { file, name } = of
  const emoji = plain(file?.sticker?.emoji ?? "")
  const instead = (
    <span className={cn("grid place-items-center text-muted-foreground", className)}>
      {emoji ? (
        <span className="font-emoji text-3xl">{inColour(emoji)}</span>
      ) : (
        <span className="caption">{m.sticker_unseen()}</span>
      )}
    </span>
  )
  return file ? (
    <Sticker of={file} label={name} instead={instead} className={cn("block", className)} />
  ) : (
    instead
  )
}

const Grid = ({ of, open }: { of: CollectedSticker[]; open(id: string): void }) => (
  <ul className="-mx-2 grid grid-cols-[repeat(auto-fill,minmax(7rem,1fr))] gap-y-2">
    {of.map((s) => (
      <li key={s.id} className="min-w-0">
        <button
          type="button"
          title={s.name}
          onClick={() => open(s.id)}
          className="grid w-full grid-cols-[minmax(0,1fr)] justify-items-center gap-1.5 p-2 outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring"
        >
          <span className="grid h-24 place-items-center">
            <Picture
              of={s}
              className={cn(isEmoji(s) ? "size-12" : "size-24", s.deletedAt && "opacity-50")}
            />
          </span>
          <span className="label flex max-w-full items-center gap-1">
            <span className="truncate">{s.name}</span>
            {s.favorite && (
              <>
                <Star aria-hidden className="size-3 shrink-0 fill-current text-muted-foreground" />
                <span className="sr-only">{m.sticker_favorite()}</span>
              </>
            )}
          </span>
        </button>
      </li>
    ))}
  </ul>
)

const formats: Record<Format, (() => string) | undefined> = {
  [Format.UNSPECIFIED]: undefined,
  [Format.STATIC]: m.sticker_static,
  [Format.ANIMATED]: m.sticker_animated,
  [Format.VIDEO]: m.sticker_video,
}

function Closely({ of, agent }: { of: CollectedSticker; agent: Agent }) {
  const { name, note, favorite, set, platform, collectedAt, deletedAt, sent, lastSentAt } = of
  const { emoji = "", format = Format.UNSPECIFIED } = of.file?.sticker ?? {}
  return (
    <DialogContent
      showCloseButton={false}
      className="max-h-[calc(100dvh-2rem)] grid-cols-[minmax(0,1fr)] grid-rows-[auto_minmax(0,1fr)] gap-0 p-0 sm:max-w-lg"
    >
      <div className="flex min-h-13 items-center gap-2.5 border-b py-1 pr-1.5 pl-4.5">
        <DialogTitle className="ui-strong min-w-0 flex-1 wrap-anywhere">{name}</DialogTitle>
        {favorite && <span className="label shrink-0">{m.sticker_favorite()}</span>}
        {deletedAt && (
          <span className="label shrink-0 text-muted-foreground">{m.sticker_deleted()}</span>
        )}
        <DialogClose
          render={
            <Button
              variant="ghost"
              size="icon"
              aria-label={m.dialog_close()}
              className="max-md:size-11 pointer-coarse:size-11"
            />
          }
        >
          <X />
        </DialogClose>
      </div>
      <div className="grid grid-cols-[minmax(0,1fr)] content-start gap-6 overflow-y-auto px-4.5 py-4.5">
        <Picture of={of} className={isEmoji(of) ? "size-20" : "size-48 max-w-full"} />
        <dl className="ui grid grid-cols-[auto_minmax(0,1fr)] items-baseline gap-x-5 gap-y-2">
          <Fact label={m.sticker_note()}>
            {note ? (
              <span className="whitespace-pre-wrap">{note}</span>
            ) : (
              <span className="text-muted-foreground">{m.sticker_no_note()}</span>
            )}
          </Fact>
          <Fact label={m.sticker_kind()}>
            {[isEmoji(of) ? m.custom_emoji() : m.sticker(), formats[format]?.()]
              .filter(Boolean)
              .join(" · ")}
          </Fact>
          {emoji && (
            <Fact label={m.sticker_stands()}>
              <span className="font-emoji">{inColour(plain(emoji))}</span>
            </Fact>
          )}
          <Fact label={m.sticker_from()}>
            {platform ? platformName(platform) : m.sticker_from_space()}
          </Fact>
          {set && <Fact label={m.sticker_set()}>{plain(set)}</Fact>}
          {collectedAt && (
            <Fact label={m.sticker_collected()}>{when(timestampMs(collectedAt))}</Fact>
          )}
          {deletedAt && <Fact label={m.sticker_gone_at()}>{when(timestampMs(deletedAt))}</Fact>}
          <Fact label={m.sticker_sent()}>
            {sent > 0 ? m.sticker_times({ count: sent }) : m.sticker_never()}
          </Fact>
          {lastSentAt && (
            <Fact label={m.sticker_last()}>
              <span className="flex flex-wrap items-baseline gap-x-3">
                {when(timestampMs(lastSentAt))}
                <LastSent of={of} agent={agent} />
              </span>
            </Fact>
          )}
        </dl>
        <History of={of} agentId={agent.id} />
      </div>
    </DialogContent>
  )
}

const Fact = ({ label, children }: { label: string; children: ReactNode }) => (
  <>
    <dt className="text-muted-foreground">{label}</dt>
    <dd className="min-w-0 wrap-anywhere">{children}</dd>
  </>
)

const link =
  "text-primary underline decoration-border underline-offset-3 hover:decoration-current max-md:-my-3 max-md:inline-block max-md:py-3"

/** The way to the message it was sent with last. Which kind of conversation that was in is
 * not told with it, and each has its own page. */
function LastSent({ of, agent }: { of: CollectedSticker; agent: Agent }) {
  const { lastConversationId: id, lastEventId: event } = of
  const main = id === agent.mainConversationId
  const inRoom = useRooms()?.some((r) => r.id === id)
  const elsewhere = !!id && !main && !inRoom
  const contacts = useContacts(agent.id, elsewhere)
  const groups = useGroups(agent.id, elsewhere)
  if (!id || (elsewhere && (contacts.isPending || groups.isPending))) return null
  return (
    <MessageLink
      agentId={agent.id}
      id={id}
      of={
        main
          ? undefined
          : {
              topic: "",
              private: !!contacts.data?.contacts.some((c) => c.id === id),
              group: !!groups.data?.groups.some((g) => g.id === id),
            }
      }
      event={event}
      className={link}
    >
      {m.sticker_message()}
    </MessageLink>
  )
}

function what({ kind, name, note }: StickerChange) {
  switch (kind) {
    case Kind.ADDED:
      return m.sticker_was_added({ name })
    case Kind.RENAMED:
      return m.sticker_was_renamed({ name })
    case Kind.NOTED:
      return note ? m.sticker_was_noted({ note }) : m.sticker_was_unnoted()
    case Kind.FAVORED:
      return m.sticker_was_favored()
    case Kind.UNFAVORED:
      return m.sticker_was_unfavored()
    case Kind.DELETED:
      return m.sticker_was_deleted()
    default:
      return m.sticker_was_changed()
  }
}

/** All that was done to it, the latest first, and by which step. */
function History({ of, agentId }: { of: CollectedSticker; agentId: string }) {
  const { data, error, refetch } = useQuery(changesOf(of.id))
  return (
    <Part title={m.sticker_history()}>
      {!data && error && <ReadFailed again={refetch} />}
      {data && (
        <ol className="border-y">
          {data.changes.map((change, i) => (
            <li
              // oxlint-disable-next-line react/no-array-index-key -- they have no ids, and none changes its place
              key={i}
              className="grid gap-0.5 border-t py-2.5 first:border-t-0"
            >
              <p className="ui wrap-anywhere whitespace-pre-wrap">{what(change)}</p>
              <p className="label flex flex-wrap gap-x-3 text-muted-foreground">
                {change.at && <span>{when(timestampMs(change.at))}</span>}
                {change.step ? (
                  <Link
                    to="/admin/agents/$agentId/timeline"
                    params={{ agentId }}
                    search={{ step: Number(change.step) }}
                    className={link}
                  >
                    {m.sticker_step()}
                  </Link>
                ) : (
                  <span>{m.sticker_by_program()}</span>
                )}
              </p>
            </li>
          ))}
        </ol>
      )}
    </Part>
  )
}
