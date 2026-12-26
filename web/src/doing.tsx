import { timestampMs, type Timestamp } from "@bufbuild/protobuf/wkt"
import { useMutation } from "@tanstack/react-query"
import { CircleStop } from "lucide-react"
import type { ReactNode } from "react"

import { Elapsed, span } from "@/elapsed"
import { api } from "@/lib/rooms"
import { m } from "@/paraglide/messages"
import { Button } from "@/ui/button"

/** A line over the words in the box one writes in. */
export const line = "ui -mt-1 flex min-h-8 min-w-0 items-center gap-3 border-b pb-1 max-md:min-h-11"

/** What is being done in a room and since when, over the words in the box one writes
 * in, and the button that has everybody there stop. */
export function Doing({
  room,
  since,
  left,
  stops = false,
  more,
  children,
}: {
  room: string
  since?: Timestamp
  /** In how many seconds it goes on, where that is what there is to say. */
  left?: number
  /** They are being stopped already. */
  stops?: boolean
  /** What else is going on. */
  more?: ReactNode
  children: ReactNode
}) {
  const stop = useMutation({ mutationFn: () => api.stop({ roomId: room }) })
  return (
    <div className={line}>
      <output className="min-w-0 flex-1 truncate">{children}</output>
      {stop.error && (
        <span role="alert" className="label shrink-0 text-stuck">
          {m.models_failed()}
        </span>
      )}
      {since && (
        <span className="label shrink-0 text-muted-foreground">
          <Elapsed key={timestampMs(since)} from={timestampMs(since)} />
        </span>
      )}
      {left !== undefined && (
        // Nobody wants every second of it read out.
        <span aria-hidden className="label shrink-0 text-muted-foreground tabular-nums">
          {span(left)}
        </span>
      )}
      {more}
      {!stops && (
        <Button
          variant="outline"
          size="sm"
          className="max-md:h-11 pointer-coarse:h-11"
          disabled={stop.isPending}
          onClick={() => stop.mutate()}
        >
          <CircleStop />
          {m.room_stop()}
        </Button>
      )}
    </div>
  )
}
