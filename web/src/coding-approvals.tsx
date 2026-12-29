import { timestampMs } from "@bufbuild/protobuf/wkt"
import { keepPreviousData, useInfiniteQuery } from "@tanstack/react-query"
import { FilePen, SquareTerminal, Wrench } from "lucide-react"
import { useState } from "react"

import { Opens, pressable, StepRow, tall } from "@/aside-part"
import { api } from "@/lib/coding"
import { firstLine, plain } from "@/lib/plain"
import { asked, type StepAt } from "@/lib/steps"
import { when } from "@/lib/when"
import { Why } from "@/models"
import { m } from "@/paraglide/messages"
import {
  CodingRequest_State as State,
  CodingStep_Kind as Kind,
  type ListAsksResponse_Ask as Ask,
} from "@rpc/letterati/v1/coding_agents_pb"
import { Button } from "@/ui/button"

/** What the user was asked to approve in a room, and what became of it, the latest
 * first, once one wants to see it. Each leads to where it was asked. */
export function Approvals({
  room,
  waiting,
  shown,
  toStep,
}: {
  room: string
  /** Those that wait, one after the other: when they change, so does this. */
  waiting: string
  shown: boolean
  toStep(place: StepAt): void
}) {
  const [open, setOpen] = useState(false)
  const { data, error, fetchNextPage, hasNextPage, isFetchingNextPage } = useInfiniteQuery({
    queryKey: ["coding", "asks", room, waiting],
    queryFn: ({ pageParam, signal }) =>
      api.listAsks({ roomId: room, before: pageParam }, { signal }),
    initialPageParam: "",
    getNextPageParam: ({ asks }, all) =>
      all.flatMap((page) => page.asks).length < all[0]!.count ? asks.at(-1)?.request?.id : null,
    placeholderData: keepPreviousData,
    enabled: shown,
    // Those that are shown until the new ones are there are the last, not older ones.
    gcTime: 0,
  })
  const count = data?.pages[0]?.count ?? 0
  if (count === 0 && !error) return null
  return (
    <section aria-label={count > 0 ? m.approvals_title({ count }) : m.approvals()}>
      {count > 0 && (
        <button
          type="button"
          aria-expanded={open}
          className={pressable}
          onClick={() => setOpen(!open)}
        >
          <span className="flex-1">{m.approvals()}</span>
          <span className="text-muted-foreground tabular-nums">{count}</span>
          <Opens open={open} />
        </button>
      )}
      {open && (
        <ul className="-mx-2 grid grid-cols-[minmax(0,1fr)]">
          {data?.pages.flatMap((page) =>
            page.asks.map((ask) => (
              <li key={ask.request!.id}>
                <Row ask={ask} toStep={toStep} />
              </li>
            )),
          )}
        </ul>
      )}
      {open && hasNextPage && (
        <Button
          variant="outline"
          size="sm"
          className={`my-1.5 ${tall}`}
          disabled={isFetchingNextPage}
          onClick={() => void fetchNextPage()}
        >
          {m.approvals_older()}
        </Button>
      )}
      {error && <Why reason={{ text: m.step_failed_load() }} />}
    </section>
  )
}

const became: Record<number, () => string> = {
  [State.WAITING]: m.approval_waiting,
  [State.APPROVED]: m.approval_approved,
  [State.APPROVED_ROOM]: m.approval_approved_room,
  [State.DENIED]: m.approval_denied,
  [State.GONE]: m.approval_gone,
}

function Row({
  ask: { request, turnId, stepId, answeredAt },
  toStep,
}: {
  ask: Ask
  toStep(place: StepAt): void
}) {
  const { kind, state, askedAt } = request!
  const { what = "", code } = asked(request!)
  const at = answeredAt ?? askedAt
  return (
    <StepRow
      icon={kind === Kind.COMMAND ? SquareTerminal : kind === Kind.EDIT ? FilePen : Wrench}
      what={firstLine(plain(what))}
      code={!!code}
      onClick={stepId ? () => toStep({ turnId, stepId }) : undefined}
    >
      {became[state]?.()}
      {at && ` · ${when(timestampMs(at))}`}
    </StepRow>
  )
}
