import { useMutation } from "@tanstack/react-query"
import { cn } from "cn"
import { CircleAlert, CircleStop, Clock, FoldVertical } from "lucide-react"

import { api, trouble } from "@/lib/coding"
import { short } from "@/lib/context"
import type { Person } from "@/lib/mention"
import { plain } from "@/lib/plain"
import { m } from "@/paraglide/messages"
import {
  CodingProblem_Kind as Problem,
  CodingState as State,
} from "@rpc/letterati/v1/coding_agents_pb"
import type { CodingAgent, CodingCompaction } from "@rpc/letterati/v1/coding_agents_pb"

/** Has the coding agent of a room make its conversation shorter for its model. */
export const useCompact = (roomId: string) =>
  useMutation({ mutationFn: () => api.compactCodingAgent({ roomId }) })

/** How it stands with one compaction, in a line among what was said: nobody said it, and
 * nobody but the user hears of it. */
export function Compacted({
  of,
  who: { name },
  coding,
  waits,
  space,
  directory,
}: {
  of: CodingCompaction
  who: Person
  coding: Pick<CodingAgent, "vendor" | "own">
  /** A turn runs, whose end it waits for. */
  waits: boolean
  space: string
  directory: string
}) {
  const { state, problem, tokensBefore, tokensAfter } = of
  const failed = state === State.FAILED
  const detail = failed && plain(problem?.detail ?? "")
  const { icon: Icon, tone } = looks(state, waits)
  return (
    <div className={cn("grid justify-items-center gap-1", tone)}>
      <p className="label flex w-full items-center gap-3 tabular-nums">
        <span aria-hidden className="h-px min-w-4 flex-1 bg-border" />
        <span className="flex min-w-0 items-center gap-1.5">
          <Icon aria-hidden className="size-3.5 shrink-0" />
          <span className="min-w-0 wrap-anywhere">{says()}</span>
        </span>
        <span aria-hidden className="h-px min-w-4 flex-1 bg-border" />
      </p>
      {detail && (
        <p className="remark max-h-32 max-w-full overflow-y-auto wrap-anywhere whitespace-pre-wrap text-muted-foreground">
          {detail}
        </p>
      )}
    </div>
  )

  function says() {
    switch (state) {
      case State.DONE:
        return tokensBefore && tokensAfter
          ? m.compact_done({
              name,
              before: short(Number(tokensBefore)),
              after: short(Number(tokensAfter)),
            })
          : m.compact_done_unmeasured({ name })
      case State.STOPPED:
        return m.compact_stopped({ name })
      case State.FAILED: {
        // Of the others there is no more to say than what stands below.
        if (!problem || problem.kind === Problem.OTHER) return m.compact_failed_unknown({ name })
        const why = trouble(problem, { name, space, directory }, coding).text
        return m.compact_failed({ name, why })
      }
      case State.RUNNING:
        return m.compact_running({ name })
      default:
        return (waits ? m.compact_waiting : m.compact_running)({ name })
    }
  }
}

function looks(state: State, waits: boolean) {
  switch (state) {
    case State.DONE:
      return { icon: FoldVertical, tone: "text-muted-foreground" }
    case State.STOPPED:
      return { icon: CircleStop, tone: "text-muted-foreground" }
    case State.FAILED:
      return { icon: CircleAlert, tone: "text-fault" }
    default:
      return state !== State.RUNNING && waits
        ? { icon: Clock, tone: "text-muted-foreground" }
        : { icon: FoldVertical, tone: "text-working" }
  }
}
