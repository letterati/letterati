import { cn } from "cn"

import { tokens, uncached } from "@/lib/agent-contexts"
import { m } from "@/paraglide/messages"
import type { ModelCall } from "@rpc/letterati/v1/timeline_pb"

/** Of the input of a step: what came out of the cache, and what did not. */
export const seen = { read: "bg-muted-foreground/40", fresh: "bg-primary" }

/** What a call of a model took, as the provider reported it. */
export function Figures({ of, took }: { of: ModelCall; took?: string }) {
  const all: [name: string, value: string, look?: string][] = [
    [m.contexts_step_input(), tokens(of.inputTokens)],
    [m.contexts_step_read(), tokens(of.cachedTokens), seen.read],
    [m.contexts_step_written(), tokens(of.writtenTokens), seen.fresh],
    [m.contexts_step_uncached(), tokens(uncached(of)), seen.fresh],
    [m.contexts_step_output(), tokens(of.outputTokens)],
  ]
  if (took) all.push([m.timeline_time_taken(), took])
  return (
    <dl className="flex flex-wrap gap-x-5 gap-y-2 tabular-nums">
      {all.map(([name, value, look]) => (
        <div key={name}>
          <dt className="caption flex items-center gap-1.5 text-muted-foreground">
            {look && <span aria-hidden className={cn("size-2 shrink-0", look)} />}
            {name}
          </dt>
          <dd className="ui">{value}</dd>
        </div>
      ))}
    </dl>
  )
}
