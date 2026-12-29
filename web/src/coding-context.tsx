import { Popover } from "@base-ui/react/popover"
import { cn } from "cn"
import { useId, useState } from "react"

import { Part, tall } from "@/aside-part"
import { useCompact } from "@/coding-compaction"
import { lengthOf, short } from "@/lib/context"
import { m } from "@/paraglide/messages"
import type { CodingAgent, CodingContext } from "@rpc/letterati/v1/coding_agents_pb"
import { Button } from "@/ui/button"

interface Of {
  room: string
  archived: boolean
  coding: Pick<CodingAgent, "turn" | "compaction">
  context: CodingContext
}

/** How long the conversation of a coding agent is, in the details of its room. */
export const Context = (of: Of) => (
  <Part title={m.context_title()}>
    <div className="pb-1.5">
      <Length {...of} />
    </div>
  </Part>
)

/** The same on the top bar: a ring that fills up to where the conversation is made
 * shorter, with the number beside it where there is room. Pressed, it shows the rest. */
export function ContextButton({ name, ...of }: Of & { name: string }) {
  const [open, setOpen] = useState(false)
  const { tokens, limit, window, near } = lengthOf(of.context)
  const end = limit || window
  const count = short(tokens)
  return (
    <Popover.Root open={open} onOpenChange={setOpen}>
      <Popover.Trigger
        render={
          <Button
            variant="ghost"
            aria-label={(!near ? m.context_of : limit > 0 ? m.context_of_near : m.context_of_full)({
              name,
              count,
            })}
            className={cn(
              "label px-2 tabular-nums max-md:size-11 pointer-coarse:h-11 pointer-coarse:min-w-11",
              near
                ? "text-caution hover:text-caution aria-expanded:text-caution"
                : "text-muted-foreground",
            )}
          />
        }
      >
        <Ring full={end > 0 ? Math.min(tokens / end, 1) : 0} />
        <span className="max-md:hidden">{count}</span>
      </Popover.Trigger>
      <Popover.Portal>
        <Popover.Positioner
          side="bottom"
          align="end"
          sideOffset={6}
          collisionPadding={12}
          className="z-50"
        >
          <Popover.Popup
            aria-label={m.context_title()}
            className="grid max-h-(--available-height) w-76 max-w-[calc(100vw-1.5rem)] grid-cols-[minmax(0,1fr)] gap-2 overflow-y-auto border bg-popover p-4 text-popover-foreground shadow-md outline-none"
          >
            <p className="label text-muted-foreground">{m.context_title()}</p>
            <Length {...of} done={() => setOpen(false)} />
          </Popover.Popup>
        </Popover.Positioner>
      </Popover.Portal>
    </Popover.Root>
  )
}

const Ring = ({ full }: { full: number }) => (
  <svg viewBox="0 0 16 16" aria-hidden className="-rotate-90" fill="none" strokeWidth={2.5}>
    <circle cx={8} cy={8} r={6} className="stroke-current opacity-25" />
    <circle
      cx={8}
      cy={8}
      r={6}
      pathLength={100}
      strokeDasharray={`${full * 100} 100`}
      className="stroke-current"
    />
  </svg>
)

/** All there is to know of that, and the button that makes it shorter now. No share of what
 * the model takes is told: a small one of a very large window is slow and dear already. */
function Length({
  room,
  archived,
  coding: { turn, compaction },
  context,
  done,
}: Of & {
  /** The core was told of it. */
  done?(): void
}) {
  const { tokens, limit, window, left, near } = lengthOf(context)
  const compact = useCompact(room)
  const note = useId()
  const whole = window || limit
  const share = (of: number) => `${Math.min(of / whole, 1) * 100}%`
  const cannot = archived
    ? m.compact_archived()
    : compaction && (turn && !compaction.beganAt ? m.compact_after_turn : m.compact_now)()
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-2">
      <p className="flex items-baseline gap-1.5 tabular-nums">
        <span className={cn("heading-2", near && "text-caution")}>{short(tokens)}</span>
        {window > 0 && <span className="label text-muted-foreground">/ {short(window)}</span>}
      </p>
      {whole > 0 && (
        <>
          <div aria-hidden className="relative py-1">
            <div className="h-1.5 bg-border">
              <div
                className={cn("h-full", near ? "bg-caution" : "bg-muted-foreground")}
                style={{ width: share(tokens) }}
              />
            </div>
            {/* Where it is made shorter by itself. */}
            {limit > 0 && limit < whole && (
              <span
                className="absolute inset-y-0 w-0.5 -translate-x-1/2 bg-muted-foreground"
                style={{ left: share(limit) }}
              />
            )}
          </div>
          <p className="caption flex flex-wrap justify-between gap-x-3 gap-y-0.5 text-muted-foreground tabular-nums">
            <span>{m.context_left({ count: short(left) })}</span>
            {limit > 0 && <span>{m.context_limit({ count: short(limit) })}</span>}
          </p>
        </>
      )}
      <div className="mt-1 flex items-center justify-between gap-3">
        <p id={note} className="remark min-w-0 text-pretty text-muted-foreground">
          {cannot || m.compact_loses()}
        </p>
        <Button
          variant="outline"
          size="sm"
          className={tall}
          aria-describedby={note}
          disabled={!!cannot || compact.isPending}
          onClick={() => compact.mutate(undefined, { onSuccess: done })}
        >
          {turn && !cannot ? m.compact_then() : m.compact()}
        </Button>
      </div>
      {compact.error && (
        <p role="alert" className="remark text-stuck">
          {m.models_failed()}
        </p>
      )}
    </div>
  )
}
