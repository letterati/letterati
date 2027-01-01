import { timestampMs, type Timestamp } from "@bufbuild/protobuf/wkt"
import { useMutation } from "@tanstack/react-query"
import { CircleStop } from "lucide-react"
import { type ReactNode, useState } from "react"

import { Elapsed, span } from "@/elapsed"
import { api } from "@/lib/rooms"
import { when } from "@/lib/when"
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
  show,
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
  /** Shows what there is to see of it. */
  show?(): void
  children: ReactNode
}) {
  const stop = useMutation({ mutationFn: () => api.stop({ roomId: room }) })
  return (
    <div className={line}>
      <output className="min-w-0 flex-1 truncate">
        {show ? (
          <button
            type="button"
            onClick={show}
            className="block w-full truncate rounded-sm text-left outline-none hover:underline hover:underline-offset-3 focus-visible:ring-2 focus-visible:ring-ring max-md:min-h-11 pointer-coarse:min-h-11"
          >
            {children}
          </button>
        ) : (
          children
        )}
      </output>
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

/** Beyond this it is the limit that keeps the agent from looking, and nothing that is
 * over in a moment. */
const soon = 60_000

/** When it turns to what was said, if whoever is there has used up how often they may
 * wake it. */
export function Waits({ room, at }: { room: string; at: number }) {
  const [now] = useState(Date.now)
  return (
    at - now > soon && (
      <Doing room={room}>
        {/* The time is what matters in it, and it stands at the end. */}
        <span className="block whitespace-normal">{m.contact_waits({ time: when(at) })}</span>
      </Doing>
    )
  )
}
