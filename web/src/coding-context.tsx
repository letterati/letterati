import { cn } from "cn"

import { Part } from "@/aside-part"
import { lengthOf, short } from "@/lib/context"
import { m } from "@/paraglide/messages"
import type { CodingContext } from "@rpc/letterati/v1/coding_agents_pb"

/** How long the conversation of a coding agent is, and how far it is to where it makes
 * that shorter by itself. No share of what the model takes is told: a small one of a
 * very large window is slow and dear already. */
export function Context({ context }: { context: CodingContext }) {
  const { tokens, limit, window, left, near } = lengthOf(context)
  return (
    <Part title={m.context_title()}>
      <p className="flex items-baseline justify-between gap-4">
        <span className="ui-strong tabular-nums">{m.context_used({ count: short(tokens) })}</span>
        {(limit > 0 || near) && (
          <span
            className={cn("label tabular-nums", near ? "text-caution" : "text-muted-foreground")}
          >
            {(!near ? m.context_left : limit > 0 ? m.context_near : m.context_full)({
              count: short(left),
            })}
          </span>
        )}
      </p>
      {limit > 0 && (
        <div aria-hidden className="h-1.5 bg-border">
          <div
            className={cn("h-full", near ? "bg-caution" : "bg-muted-foreground")}
            style={{ width: `${Math.min(tokens / limit, 1) * 100}%` }}
          />
        </div>
      )}
      {limit + window > 0 && (
        <p className="caption text-muted-foreground tabular-nums">
          {[
            limit > 0 && m.context_limit({ count: short(limit) }),
            window > 0 && m.context_window({ count: short(window) }),
          ]
            .filter(Boolean)
            .join(" · ")}
        </p>
      )}
    </Part>
  )
}
