import { cn } from "cn"

import { cacheName, cacheRule, fellShort } from "@/lib/agent-contexts"
import { CacheUse_State as State, type ModelCall } from "@rpc/letterati/v1/timeline_pb"

/** How a call of a model used the provider's cache. The core judges it, and the timeline
 * and the page of a context say it with the same words. */
export function CacheUse({
  of,
  sinceMs,
  alone = false,
}: {
  of: ModelCall
  /** How long the call before was ago, where that is known. */
  sinceMs?: number
  /** It stands among other things, and not in a column of its own. */
  alone?: boolean
}) {
  const state = of.cache?.state
  return (
    <span
      title={cacheRule(of, sinceMs) || undefined}
      className={cn(
        state === State.HIT && "text-done",
        fellShort(of.cache) && "text-caution",
        "wrap-anywhere",
      )}
    >
      {cacheName(of, alone)}
    </span>
  )
}
