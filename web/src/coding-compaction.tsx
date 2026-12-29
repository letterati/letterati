import { useMutation } from "@tanstack/react-query"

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
  return (
    <div className="grid gap-1 text-muted-foreground">
      <p className="label wrap-anywhere tabular-nums">{says()}</p>
      {detail && (
        <p className="remark max-h-32 overflow-y-auto wrap-anywhere whitespace-pre-wrap">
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
