import { ContextMenu } from "@base-ui/react/context-menu"
import { useMutation } from "@tanstack/react-query"
import { cn } from "cn"
import { Archive, ArchiveRestore, CheckCheck, Ellipsis, Pencil, Pin, PinOff } from "lucide-react"
import { type ReactNode, type RefObject, useEffect, useRef, useState } from "react"

import { unarchive, useArchive } from "@/archive"
import { api, longestTopic, refreshArchived } from "@/lib/rooms"
import { readAll } from "@/lib/talk"
import { m } from "@/paraglide/messages"
import type { Room } from "@rpc/letterati/v1/rooms_pb"
import { Button } from "@/ui/button"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/ui/dropdown-menu"

/** A room, and what can be done with it from here: in a menu where the pointer is or
 * after a long press, and with a mouse or the keyboard also at the end of the row, in the
 * place of how it stands with the room. */
export function ActionRow({
  room,
  archived = false,
  portrait,
  className,
  children,
}: {
  room: Room
  /** Of an archived one nobody tells the page. */
  archived?: boolean
  portrait: ReactNode
  /** Of the field in which one renames it. */
  className: string
  /** The link to the room, with its topic as it will be. */
  children(topic: string): ReactNode
}) {
  const { id: roomId, topic, pinned, unread } = room
  const [renaming, setRenaming] = useState(false)
  const [pressed, setPressed] = useState(false)
  const field = useRef<HTMLInputElement>(null)
  const whole = useRef<HTMLDivElement>(null)
  /** Whether the keyboard is to go on from the row, once that is there again. */
  const back = useRef(false)
  useEffect(() => {
    if (renaming || !back.current) return
    back.current = false
    whole.current?.querySelector("a")?.focus()
  }, [renaming])
  const after = () => (archived ? refreshArchived() : undefined)
  const act = useMutation({
    mutationFn: (what: () => Promise<unknown>) => what(),
    onSuccess: after,
  })
  const rename = useMutation({
    mutationFn: (to: string) => api.rename({ roomId, topic: to }),
    onSuccess: after,
  })
  const { archive, dialog, failed } = useArchive(room)
  const [Put, put, putName, move] = archived
    ? [
        ArchiveRestore,
        m.room_unarchive(),
        m.room_unarchive_name({ topic }),
        () => act.mutate(() => unarchive(roomId)),
      ]
    : [Archive, m.room_archive(), m.room_archive_name({ topic }), archive]
  const shown = rename.isPending ? rename.variables : topic

  function renamed(to: string | undefined, byKey: boolean) {
    back.current = byKey
    setRenaming(false)
    const next = to?.trim().replaceAll(/\s+/g, " ")
    if (next && next !== topic) rename.mutate(next)
  }

  const menu = (
    <DropdownMenuContent
      className="w-auto min-w-40"
      // The field is there already when the menu closes.
      finalFocus={() => field.current ?? true}
    >
      {!archived && (
        <DropdownMenuItem
          onClick={() => act.mutate(() => api.setPinned({ roomId, pinned: !pinned }))}
        >
          {pinned ? <PinOff /> : <Pin />}
          {pinned ? m.room_unpin() : m.room_pin()}
        </DropdownMenuItem>
      )}
      <DropdownMenuItem onClick={() => setRenaming(true)}>
        <Pencil />
        {m.room_rename()}
      </DropdownMenuItem>
      {unread > 0 && (
        <DropdownMenuItem onClick={() => act.mutate(() => readAll(room))}>
          <CheckCheck />
          {m.room_mark_read()}
        </DropdownMenuItem>
      )}
      <DropdownMenuSeparator />
      <DropdownMenuItem onClick={move}>
        <Put />
        {put}
      </DropdownMenuItem>
    </DropdownMenuContent>
  )

  return (
    <div>
      <div ref={whole} className="group/room relative">
        <ContextMenu.Root open={pressed} onOpenChange={setPressed} disabled={renaming}>
          <ContextMenu.Trigger
            // Lifting the finger after a long press is no press on the row.
            onClickCapture={(e) => pressed && e.preventDefault()}
          >
            {renaming ? (
              <Topic
                of={topic}
                portrait={portrait}
                field={field}
                className={className}
                done={renamed}
              />
            ) : (
              children(shown)
            )}
          </ContextMenu.Trigger>
          {menu}
        </ContextMenu.Root>
        {/* It stays while one renames the room: the menu closes at it. */}
        <div
          className={cn(
            "absolute inset-y-0 right-1 flex items-center opacity-0 room-used:opacity-100",
            // To put rooms back is what one is at that page for, so a finger finds it too.
            archived ? "[@media(hover:none)]:opacity-100" : "[@media(hover:none)]:hidden",
            renaming && "invisible",
          )}
        >
          <Button
            variant="ghost"
            size="icon-xs"
            aria-label={putName}
            title={put}
            className={cn(small, "[@media(hover:none)]:hidden")}
            onClick={move}
          >
            <Put />
          </Button>
          <DropdownMenu>
            <DropdownMenuTrigger
              render={
                <Button
                  variant="ghost"
                  size="icon-xs"
                  aria-label={m.room_more({ topic })}
                  className={small}
                />
              }
            >
              <Ellipsis />
            </DropdownMenuTrigger>
            {menu}
          </DropdownMenu>
        </div>
      </div>
      {(act.error || rename.error || failed) && (
        <p role="alert" className="caption px-2 py-1 text-pretty text-stuck">
          {m.models_failed()}
        </p>
      )}
      {dialog}
    </div>
  )
}

const small =
  "text-muted-foreground hover:text-foreground [&_svg]:size-4! [@media(hover:none)]:size-11"

/** What a room is about, to be changed in the place of its row. It is done once: closing
 * it takes the focus from it as well. */
function Topic({
  of: topic,
  portrait,
  field,
  className,
  done,
}: {
  of: string
  portrait: ReactNode
  field: RefObject<HTMLInputElement | null>
  className: string
  /** Without words nothing is to change. */
  done(to: string | undefined, byKey: boolean): void
}) {
  const over = useRef(false)
  function finish(to: string | undefined, byKey: boolean) {
    if (over.current) return
    over.current = true
    done(to, byKey)
  }
  return (
    <div className={cn(className, "bg-sidebar-accent ring-2 ring-ring ring-inset")}>
      {portrait}
      <input
        ref={field}
        defaultValue={topic}
        maxLength={longestTopic}
        aria-label={m.room_topic()}
        autoComplete="off"
        spellCheck={false}
        className="min-w-0 flex-1 bg-transparent outline-none max-md:text-base"
        onFocus={(e) => e.currentTarget.select()}
        onBlur={(e) => finish(e.currentTarget.value, false)}
        onKeyDown={(e) => {
          if (e.nativeEvent.isComposing) return
          if (e.key === "Enter") finish(e.currentTarget.value, true)
          else if (e.key === "Escape") finish(undefined, true)
        }}
      />
    </div>
  )
}
