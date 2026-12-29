import { cn } from "cn"
import { useState } from "react"

import { Opens, pressable } from "@/aside-part"
import { lengthOf, short } from "@/lib/context"
import { m } from "@/paraglide/messages"
import type { CodingContext } from "@rpc/letterati/v1/coding_agents_pb"

/** How long the conversation of a coding agent is, and how far it is to where it makes
 * that shorter by itself. No share of what the model takes is told: a small one of a
 * very large window is slow and dear already. */
export function Context({ context }: { context: CodingContext }) {
  const { tokens, limit, window, left, near } = lengthOf(context)
  const [open, setOpen] = useState(false)
  const ends = [
    limit > 0 && m.context_limit({ count: short(limit) }),
    window > 0 && m.context_window({ count: short(window) }),
  ].filter(Boolean)
  const says = (
    <>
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
    </>
  )
  return (
    <div className="pb-1.5">
      {ends.length > 0 ? (
        <button
          type="button"
          aria-expanded={open}
          className={pressable}
          onClick={() => setOpen(!open)}
        >
          {says}
          <Opens open={open} />
        </button>
      ) : (
        <p className="ui flex min-h-9 items-center gap-2">{says}</p>
      )}
      {limit > 0 && (
        <div aria-hidden className="h-0.5 bg-border">
          <div
            className={cn("h-full", near ? "bg-caution" : "bg-muted-foreground")}
            style={{ width: `${Math.min(tokens / limit, 1) * 100}%` }}
          />
        </div>
      )}
      {open && (
        <p className="caption pt-2 text-muted-foreground tabular-nums">{ends.join(" · ")}</p>
      )}
    </div>
  )
}
