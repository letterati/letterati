import { useMutation } from "@tanstack/react-query"
import { useRouter } from "@tanstack/react-router"
import { useState } from "react"

import { personOf } from "@/lib/coding"
import { locale } from "@/lib/look"
import { api, refreshArchived } from "@/lib/rooms"
import { Why } from "@/models"
import { m } from "@/paraglide/messages"
import type { Room } from "@rpc/letterati/v1/rooms_pb"
import { Button } from "@/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogTitle } from "@/ui/dialog"

/** What ends for good when a room is archived, in words. */
function ending({ codingAgent, underWay }: Room) {
  if (!underWay) return []
  const { turns, subagents, backgroundCommands: commands } = underWay
  return [
    turns > 0 && m.archive_ends_turn({ name: codingAgent ? personOf(codingAgent).name : "" }),
    subagents > 0 && m.archive_ends_subagents({ count: subagents }),
    commands > 0 && m.archive_ends_commands({ count: commands }),
  ].filter((words) => words !== false)
}

/** Archives a room: at once, since it can be brought back, or where that ends something
 * for good, when the user has read what. `dialog` is to be drawn for that. */
export function useArchive(room: Room) {
  const router = useRouter()
  const [asked, setAsked] = useState(false)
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
  const ends = ending(room)
  const list = new Intl.ListFormat(locale.get(), { type: "conjunction" })
  return {
    archive() {
      if (ends.length > 0) setAsked(true)
      else act.mutate()
    },
    pending: act.isPending,
    failed: !!act.error && !asked,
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
