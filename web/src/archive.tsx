import { useMutation } from "@tanstack/react-query"
import { useRouter } from "@tanstack/react-router"
import { ArchiveRestore } from "lucide-react"
import { useState } from "react"

import { personOf } from "@/lib/coding"
import { locale } from "@/lib/look"
import { api, refreshArchived } from "@/lib/rooms"
import { countAlive } from "@/lib/terminals"
import { Why } from "@/models"
import { m } from "@/paraglide/messages"
import type { Room } from "@rpc/letterati/v1/rooms_pb"
import { Button } from "@/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogTitle } from "@/ui/dialog"

/** What ends for good when a room is archived, in words. */
function ending({ codingAgent, underWay }: Room, terminals: number) {
  const { turns = 0, subagents = 0, backgroundCommands: commands = 0 } = underWay ?? {}
  return [
    turns > 0 && m.archive_ends_turn({ name: codingAgent ? personOf(codingAgent).name : "" }),
    subagents > 0 && m.archive_ends_subagents({ count: subagents }),
    commands > 0 && m.archive_ends_commands({ count: commands }),
    terminals > 0 && m.archive_ends_terminals({ count: terminals }),
  ].filter((words) => words !== false)
}

/** Puts a room back on the list. */
export async function unarchive(roomId: string) {
  await api.unarchive({ roomId })
  await refreshArchived()
}

const useUnarchive = (roomId: string) => useMutation({ mutationFn: () => unarchive(roomId) })

/** That a room is archived, where one writes in it. */
export function Shelved({ room }: { room: string }) {
  const { mutate, isPending, error } = useUnarchive(room)
  return (
    <span className="flex flex-wrap items-center gap-x-3 gap-y-1">
      {m.room_is_archived()}
      <Button
        variant="outline"
        size="xs"
        className="max-md:h-11 pointer-coarse:h-11"
        disabled={isPending}
        onClick={() => mutate()}
      >
        <ArchiveRestore />
        {m.room_unarchive()}
      </Button>
      {error && <span className="text-stuck">{m.models_failed()}</span>}
    </span>
  )
}

/** The same beside the room. */
export function PutBack({ room, className }: { room: string; className: string }) {
  const { mutate, isPending, error } = useUnarchive(room)
  return (
    <div className="grid justify-items-start gap-1.5 px-4 py-4">
      <Button variant="outline" className={className} disabled={isPending} onClick={() => mutate()}>
        <ArchiveRestore />
        {m.room_unarchive()}
      </Button>
      {error && <Why reason={{ text: m.models_failed() }} />}
    </div>
  )
}

/** Archives a room: at once, since it can be brought back, or where that ends something
 * for good, when the user has read what. `dialog` is to be drawn for that. */
export function useArchive(room: Room) {
  const router = useRouter()
  const [asked, setAsked] = useState(false)
  const [terminals, setTerminals] = useState(0)
  // The row or the pane this is pressed in may be gone before the core has answered, so
  // what comes after is a part of it.
  const act = useMutation({
    mutationFn: async () => {
      await api.archive({ roomId: room.id })
      void refreshArchived()
      if (router.state.location.pathname === `/rooms/${room.id}`) await router.navigate({ to: "/" })
    },
    onSuccess: () => setAsked(false),
  })
  // Which terminals still run only the machine knows, so it is asked when it matters.
  const look = useMutation({
    mutationFn: () => (room.place?.spaceId ? countAlive(room.id) : Promise.resolve(0)),
    onSuccess(count) {
      setTerminals(count)
      if (ending(room, count).length > 0) setAsked(true)
      else act.mutate()
    },
  })
  const ends = ending(room, terminals)
  const list = new Intl.ListFormat(locale.get(), { type: "conjunction" })
  return {
    archive() {
      if (!look.isPending && !act.isPending) look.mutate()
    },
    pending: look.isPending || act.isPending,
    failed: !!(look.error || act.error) && !asked,
    dialog: (
      <Dialog open={asked} onOpenChange={setAsked}>
        <DialogContent showCloseButton={false}>
          <DialogTitle className="ui-strong text-pretty wrap-anywhere">
            {m.archive_ask({ topic: room.topic })}
          </DialogTitle>
          {/* It may all have ended while one was asked. */}
          <DialogDescription className="ui text-pretty text-foreground">
            {ends.length > 0 && m.archive_ends({ what: list.format(ends) })}
          </DialogDescription>
          {act.error && <Why reason={{ text: m.models_failed() }} />}
          <DialogFooter>
            <Button variant="outline" className="max-md:h-11" onClick={() => setAsked(false)}>
              {m.archive_not()}
            </Button>
            <Button
              variant="destructive"
              className="max-md:h-11"
              disabled={act.isPending}
              onClick={() => act.mutate()}
            >
              {ends.length > 0 ? m.archive_stop() : m.room_archive()}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    ),
  }
}
