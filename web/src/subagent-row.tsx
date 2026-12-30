import { timestampMs } from "@bufbuild/protobuf/wkt"
import { cn } from "cn"
import { createContext, useContext, useEffect, useRef } from "react"

import { Elapsed, span } from "@/elapsed"
import { wanted } from "@/lib/aside"
import { type StepAt, taskOf, took } from "@/lib/steps"
import { m } from "@/paraglide/messages"
import { CodingState as State, type CodingStep } from "@rpc/letterati/v1/coding_agents_pb"

/** The pages of the subagents of a room, by those who have a line that leads to one. */
export const SubagentPages = createContext<
  { opened?: StepAt; open(place: StepAt): void } | undefined
>(undefined)

/** The turn whose steps are shown, for those among them that lead to a page. */
export const OfTurn = createContext("")

/** What opens the page of a subagent of the turn around it. */
export function useSubagentPage() {
  const pages = useContext(SubagentPages)
  const turnId = useContext(OfTurn)
  return pages && { open: ({ id }: CodingStep) => pages.open({ turnId, stepId: id }) }
}

/** Where it stands, in a word. */
export const stateOf = ({ state }: CodingStep) =>
  ({
    [State.DONE as number]: m.subagent_done(),
    [State.FAILED]: m.step_failed(),
    [State.STOPPED]: m.turn_stopped(),
    [State.UNANSWERED]: m.step_unanswered(),
  })[state] ?? m.subagent_running()

/** Whether it is at work, at a glance. How it ended is said in words, and none of them
 * stands out: whoever sent it out deals with that. */
export const Dot = ({ state }: CodingStep) => (
  <span
    aria-hidden
    className={cn(
      "size-1.75 shrink-0 rounded-full",
      state === State.RUNNING ? "bg-working" : "border-[1.5px] border-muted-foreground/60",
    )}
  />
)

/** How long it has worked, or did. */
export function Worked({ step }: { step: CodingStep }) {
  const seconds = took(step)
  if (seconds !== undefined) return span(seconds)
  return step.startedAt && <Elapsed from={timestampMs(step.startedAt)} />
}

/** A subagent where it was sent out: one quiet line, which opens its page. */
export function SubagentRow({ turnId, step }: { turnId: string; step: CodingStep }) {
  const pages = useContext(SubagentPages)
  const button = useRef<HTMLButtonElement>(null)
  const sought = wanted.use()?.stepId === step.id
  useEffect(() => {
    if (!sought) return
    button.current?.scrollIntoView({ block: "center" })
    button.current?.focus({ preventScroll: true })
    wanted.set(undefined)
  }, [sought])
  return (
    <button
      ref={button}
      type="button"
      title={taskOf(step)}
      aria-expanded={pages?.opened?.stepId === step.id}
      onClick={() => pages?.open({ turnId, stepId: step.id })}
      className="ui flex min-h-8 w-full min-w-0 items-center gap-2 px-1 text-left outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset aria-expanded:bg-muted pointer-coarse:min-h-11"
    >
      <span className="flex size-4 shrink-0 items-center justify-center">
        <Dot {...step} />
      </span>
      <span className="min-w-0 truncate">{taskOf(step)}</span>
      <span className="label mr-auto shrink-0 text-muted-foreground">{stateOf(step)}</span>
      <span className="label shrink-0 text-muted-foreground tabular-nums">
        <Worked step={step} />
      </span>
    </button>
  )
}
