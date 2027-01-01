import { useMutation } from "@tanstack/react-query"
import { cn } from "cn"
import {
  ArrowLeft,
  ChevronLeft,
  ChevronRight,
  CircleStop,
  Maximize2,
  Minimize2,
  X,
} from "lucide-react"
import { type ReactNode, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react"

import type { Pane } from "@/aside"
import { api } from "@/lib/coding"
import { useLiveTurn, withLiveSteps } from "@/lib/live"
import { firstLine } from "@/lib/plain"
import { byParent, counted, type StepAt, taskOf } from "@/lib/steps"
import { useStep, useSteps } from "@/lib/turns"
import { Article } from "@/markdown"
import { Why } from "@/models"
import { m } from "@/paraglide/messages"
import { Dot, OfTurn, stateOf, SubagentRow, Worked } from "@/subagent-row"
import { type Room, Steps } from "@/turn"
import {
  type CodingStep,
  CodingStep_Kind as Kind,
  CodingState as State,
  type CodingTask,
  type CodingTurn,
} from "@rpc/letterati/v1/coding_agents_pb"
import { Button } from "@/ui/button"
import { Tooltip, TooltipContent, TooltipTrigger } from "@/ui/tooltip"

const nothing: CodingStep[] = []
const isAgent = ({ kind }: CodingStep) => kind === Kind.AGENT

/** All that one subagent did: what it was told, its steps, those it sent out itself and
 * what it reported; and the way to the others that were sent out with it. */
export function Subagent({
  at,
  turn,
  name,
  revision,
  tasks,
  roomId,
  room,
  pane,
}: {
  at: StepAt
  /** The turn it was sent out in, once that is known. */
  turn?: CodingTurn
  /** What the coding agent is called that it belongs to. */
  name: string
  revision: bigint
  /** What goes on in the room. */
  tasks: CodingTask[]
  roomId: string
  room: Room
  pane: Pane
}) {
  const { turnId, stepId } = at
  const { steps, known, error, retry } = useSteps({ id: turnId }, revision)
  const live = useLiveTurn(turnId)
  const all = useMemo(() => byParent(steps ?? nothing), [steps])
  const find = (id: bigint) => steps?.find((s) => s.id === id)
  const step = find(stepId) ?? turn?.agents.find((a) => a.id === stepId)
  const parent = step?.parent ? find(step.parent) : undefined
  const childSteps = useMemo(
    () =>
      step?.key
        ? withLiveSteps(all.get(stepId) ?? nothing, live, step.key, known, revision)
        : (all.get(stepId) ?? nothing),
    [all, stepId, step, live, known, revision],
  )
  const together = step
    ? (all.get(step.parent)?.filter(isAgent) ?? turn?.agents ?? nothing)
    : nothing
  const page = useRef<HTMLElement>(null)
  // The line that led here from another page went with that.
  const shown = useRef(stepId)
  useEffect(() => {
    if (shown.current === stepId) return
    shown.current = stepId
    if (document.activeElement === document.body) page.current?.focus({ preventScroll: true })
  }, [stepId])
  return (
    // oxlint-disable-next-line jsx-a11y/no-noninteractive-element-interactions -- the keys are those of what is in it
    <section
      ref={page}
      tabIndex={-1}
      aria-label={step ? taskOf(step) : m.task_agent()}
      className="flex min-h-0 flex-1 flex-col outline-none"
      onKeyDown={(event) => {
        if (event.key !== "Escape" || event.defaultPrevented) return
        if (pane.big) pane.setBig(false)
        else pane.closeAgent()
      }}
    >
      <Head
        turnId={turnId}
        step={step}
        parent={parent}
        count={steps && counted(all.get(stepId) ?? nothing)}
        task={tasks.find((t) => t.step!.id === stepId)}
        roomId={roomId}
        pane={pane}
      />
      <Among turnId={turnId} steps={together} here={stepId} pane={pane}>
        <Body key={String(stepId)} running={step?.state === State.RUNNING} mark={childSteps}>
          <OfTurn value={turnId}>
            {step && steps ? (
              <Did turnId={turnId} step={step} steps={childSteps} name={name} room={room} />
            ) : error ? (
              <div className="flex items-center gap-3">
                <p role="alert" className="ui text-stuck">
                  {m.step_failed_load()}
                </p>
                <Button variant="outline" size="sm" className="max-md:h-11" onClick={retry}>
                  {m.first_again()}
                </Button>
              </div>
            ) : (
              <p className="ui text-muted-foreground">
                {steps ? m.subagent_unknown() : m.turn_loading()}
              </p>
            )}
          </OfTurn>
        </Body>
      </Among>
    </section>
  )
}

/** A button of the head that shows only an icon. */
const Icon = ({
  name,
  children,
  ...props
}: {
  name: string
  children: ReactNode
  disabled?: boolean
  onClick(): void
}) => (
  <Tooltip>
    <TooltipTrigger
      render={
        <Button
          variant="ghost"
          size="icon"
          aria-label={name}
          className="shrink-0 text-muted-foreground max-md:size-11 pointer-coarse:size-11"
          {...props}
        />
      }
    >
      {children}
    </TooltipTrigger>
    <TooltipContent>{name}</TooltipContent>
  </Tooltip>
)

function Head({
  turnId,
  step,
  parent,
  count,
  task,
  roomId,
  pane,
}: {
  turnId: string
  step?: CodingStep
  /** The one that sent it out, if that was not the coding agent. */
  parent?: CodingStep
  count?: number
  /** There while it is at work. */
  task?: CodingTask
  roomId: string
  pane: Pane
}) {
  const { covers, big } = pane
  const title = step ? taskOf(step) : m.task_agent()
  const end = useMutation({
    mutationFn: () => api.endCodingTasks({ roomId, stepIds: [step!.id] }),
  })
  const ending = !!task?.ending || end.isPending
  return (
    <div className="shrink-0 border-b">
      <div className="flex h-14 items-center gap-1 px-3 max-md:px-1.5">
        {(covers || !!step?.parent) && (
          <Button
            data-back
            variant="ghost"
            size="icon"
            aria-label={parent ? m.subagent_back({ name: taskOf(parent) }) : m.aside_back()}
            className="shrink-0 max-md:size-11 pointer-coarse:size-11"
            onClick={() =>
              step?.parent ? pane.backTo({ turnId, stepId: step.parent }) : pane.closeAgent()
            }
          >
            <ArrowLeft />
          </Button>
        )}
        <div className="grid min-w-0 flex-1 px-1.5">
          <h2 className="ui-strong truncate" title={title}>
            {title}
          </h2>
          {step && (
            <p className="caption truncate text-muted-foreground tabular-nums">
              {parent && `${m.subagent_by({ name: taskOf(parent) })} · `}
              {ending ? m.task_stopping() : stateOf(step)}
              {count !== undefined && ` · ${m.turn_steps({ count })}`}
              {" · "}
              <Worked step={step} />
              {!ending && task?.resisted && (
                <span className="text-stuck"> · {m.task_resisted()}</span>
              )}
            </p>
          )}
        </div>
        {task?.canEnd && (
          <Icon name={m.task_stop()} disabled={ending} onClick={() => end.mutate()}>
            <CircleStop />
          </Icon>
        )}
        {!covers && (
          <>
            <Icon
              name={big ? m.subagent_smaller() : m.subagent_larger()}
              onClick={() => pane.setBig(!big)}
            >
              {big ? <Minimize2 /> : <Maximize2 />}
            </Icon>
            <Icon name={m.dialog_close()} onClick={pane.closeAgent}>
              <X />
            </Icon>
          </>
        )}
      </div>
      {task && end.error && (
        <div className="px-4 pb-2">
          <Why reason={{ text: m.models_failed() }} />
        </div>
      )}
    </div>
  )
}

/** Puts the way to the others that were sent out with it around a page: all of them above
 * it, or where there is little room the one before and the one after, below it. */
function Among({
  turnId,
  steps,
  here,
  pane: { covers, turnTo },
  children,
}: {
  turnId: string
  steps: CodingStep[]
  here: bigint
  pane: Pane
  children: ReactNode
}) {
  const at = steps.findIndex((s) => s.id === here)
  const many = steps.length > 1 && at >= 0
  const go = (to: CodingStep) => turnTo({ turnId, stepId: to.id })
  const beside = (to: CodingStep | undefined, after: boolean) => (
    <Button
      variant="ghost"
      className={cn(
        "h-11 min-w-0 flex-1 text-muted-foreground",
        after ? "justify-end" : "justify-start",
        !to && "invisible",
      )}
      onClick={() => to && go(to)}
    >
      {!after && <ChevronLeft />}
      <span className="truncate">{to && taskOf(to)}</span>
      {after && <ChevronRight />}
    </Button>
  )
  return (
    <>
      {many && !covers && (
        <nav
          aria-label={m.subagent_others()}
          className="flex max-h-28 shrink-0 flex-wrap gap-0.5 overflow-y-auto border-b px-3 py-1.5"
        >
          {steps.map((s) => (
            <button
              key={s.id}
              type="button"
              title={taskOf(s)}
              aria-current={s.id === here || undefined}
              onClick={() => go(s)}
              className="label flex min-h-7 max-w-56 min-w-0 items-center gap-1.5 px-2 text-muted-foreground outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset aria-[current]:bg-muted aria-[current]:text-foreground pointer-coarse:min-h-11"
            >
              <Dot state={s.state} />
              <span className="truncate">{taskOf(s)}</span>
            </button>
          ))}
        </nav>
      )}
      {children}
      {many && covers && (
        <nav
          aria-label={m.subagent_others()}
          className="flex shrink-0 items-center border-t px-1.5 pb-[env(safe-area-inset-bottom)]"
        >
          {beside(steps[at - 1], false)}
          <span className="caption shrink-0 px-2 text-muted-foreground tabular-nums">
            {at + 1} / {steps.length}
          </span>
          {beside(steps[at + 1], true)}
        </nav>
      )}
    </>
  )
}

/** How near its end the page goes on with what is new, in pixels. */
const near = 40

/** What scrolls. While it is at work and one is at the end, one stays there. */
function Body({
  running,
  mark,
  children,
}: {
  running: boolean
  /** Changes with what is in it. */
  mark: unknown
  children: ReactNode
}) {
  const box = useRef<HTMLDivElement>(null)
  const atEnd = useRef(true)
  const ran = useRef(false)
  const seen = useRef(mark)
  useLayoutEffect(() => {
    const el = box.current!
    seen.current = mark
    if (running && atEnd.current) el.scrollTop = el.scrollHeight
    // Its report begins where its steps ended, below what is seen.
    else if (ran.current && !running && atEnd.current) el.scrollTop += el.clientHeight * 0.4
    ran.current = running
  }, [running, mark])
  return (
    <div
      ref={box}
      className="min-h-0 flex-1 overflow-x-hidden overflow-y-auto overscroll-contain"
      onScroll={({ currentTarget: el }) => {
        atEnd.current = el.scrollHeight - el.scrollTop - el.clientHeight < near
      }}
    >
      <div className="mx-auto grid w-full max-w-190 grid-cols-[minmax(0,1fr)] gap-1 px-4 pt-3 pb-8">
        {children}
      </div>
    </div>
  )
}

const Missing = ({ children }: { children: string }) => (
  <p className="ui p-1 text-muted-foreground">{children}</p>
)

/** In the order it came, so that nothing moves when it ends while one looks: its steps are
 * open from the start only while it is at work. */
function Did({
  turnId,
  step,
  steps,
  name,
  room,
}: {
  turnId: string
  step: CodingStep
  steps: CodingStep[]
  name: string
  room: Room
}) {
  const [told, setTold] = useState(false)
  const [open, setOpen] = useState(step.state === State.RUNNING)
  const { step: whole, error } = useStep(step)
  const { text, output } = whole ?? step
  const sent = steps.filter(isAgent)
  return (
    <>
      {text ? (
        <Fold name={m.subagent_told()} brief={firstLine(text)} open={told} turn={setTold}>
          <div className="py-1 pl-7">
            <Article>{text}</Article>
          </div>
        </Fold>
      ) : (
        whole && <Missing>{m.subagent_no_told({ name })}</Missing>
      )}
      {steps.length > 0 ? (
        <Fold
          name={m.subagent_steps()}
          brief={m.turn_steps({ count: counted(steps) })}
          open={open}
          turn={setOpen}
        >
          <Steps steps={steps} room={room} />
        </Fold>
      ) : (
        <Missing>{m.subagent_no_steps()}</Missing>
      )}
      {sent.length > 0 && (
        <ul className="grid grid-cols-[minmax(0,1fr)]">
          {sent.map((s) => (
            <li key={s.id}>
              <SubagentRow turnId={turnId} step={s} />
            </li>
          ))}
        </ul>
      )}
      {error && (
        <p role="alert" className="ui px-1 text-stuck">
          {m.step_failed_load()}
        </p>
      )}
      {output ? (
        <div className="px-1 pt-4">
          <Article>{output}</Article>
        </div>
      ) : (
        whole && step.state === State.DONE && <Missing>{m.subagent_no_report({ name })}</Missing>
      )}
    </>
  )
}

/** A part of the page in one line, until it is opened. */
const Fold = ({
  name,
  brief,
  open,
  turn,
  children,
}: {
  name: string
  brief: string
  open: boolean
  turn(open: boolean): void
  children: ReactNode
}) => (
  <section className="grid grid-cols-[minmax(0,1fr)]">
    <button
      type="button"
      aria-expanded={open}
      onClick={() => turn(!open)}
      className="ui flex min-h-8 w-full min-w-0 items-center gap-2 px-1 text-left outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset pointer-coarse:min-h-11"
    >
      <ChevronRight className={cn("size-4 shrink-0 text-muted-foreground", open && "rotate-90")} />
      <span className="shrink-0">{name}</span>
      <span className="label min-w-0 truncate text-muted-foreground">{!open && brief}</span>
    </button>
    {open && children}
  </section>
)
