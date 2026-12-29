import { cn } from "cn"
import { useId, useState } from "react"

import { Opens, pressable, tall } from "@/aside-part"
import { useCompact } from "@/coding-compaction"
import { lengthOf, short } from "@/lib/context"
import { m } from "@/paraglide/messages"
import type { CodingAgent, CodingContext } from "@rpc/letterati/v1/coding_agents_pb"
import { Button } from "@/ui/button"

/** How long the conversation of a coding agent is, and how far it is to where it makes
 * that shorter by itself. No share of what the model takes is told: a small one of a
 * very large window is slow and dear already. Opened, it can be made shorter now. */
export function Context({
  room,
  archived,
  coding: { turn, compaction },
  context,
}: {
  room: string
  archived: boolean
  coding: Pick<CodingAgent, "turn" | "compaction">
  context: CodingContext
}) {
  const { tokens, limit, window, left, near } = lengthOf(context)
  const [open, setOpen] = useState(false)
  const compact = useCompact(room)
  const note = useId()
  const cannot = archived
    ? m.compact_archived()
    : compaction && (turn && !compaction.beganAt ? m.compact_after_turn : m.compact_now)()
  const ends = [
    limit > 0 && m.context_limit({ count: short(limit) }),
    window > 0 && m.context_window({ count: short(window) }),
  ].filter(Boolean)
  return (
    <div className="pb-1.5">
      <button
        type="button"
        aria-expanded={open}
        className={pressable}
        onClick={() => setOpen(!open)}
      >
        <span className="shrink-0 text-muted-foreground">{m.context_title()}</span>
        <span className="min-w-0 flex-1 text-right text-pretty tabular-nums">
          {short(tokens)}
          {(limit > 0 || near) && (
            <span className={near ? "text-caution" : "text-muted-foreground"}>
              {" · "}
              {(!near ? m.context_left : limit > 0 ? m.context_near : m.context_full)({
                count: short(left),
              })}
            </span>
          )}
        </span>
        <Opens open={open} />
      </button>
      {limit > 0 && (
        <div aria-hidden className="h-0.5 bg-border">
          <div
            className={cn("h-full", near ? "bg-caution" : "bg-muted-foreground")}
            style={{ width: `${Math.min(tokens / limit, 1) * 100}%` }}
          />
        </div>
      )}
      {open && (
        <div className="grid gap-2 pt-2">
          {ends.length > 0 && (
            <p className="caption text-muted-foreground tabular-nums">{ends.join(" · ")}</p>
          )}
          <div className="flex items-center justify-between gap-3">
            <p id={note} className="remark min-w-0 text-pretty text-muted-foreground">
              {cannot || m.compact_loses()}
            </p>
            <Button
              variant="outline"
              size="sm"
              className={tall}
              aria-describedby={note}
              disabled={!!cannot || compact.isPending}
              onClick={() => compact.mutate()}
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
      )}
    </div>
  )
}
