import { timestampMs } from "@bufbuild/protobuf/wkt"
import { useMutation } from "@tanstack/react-query"
import { cn } from "cn"
import { Bot, CircleStop, SquareTerminal } from "lucide-react"

import { Part, StepRow, tall } from "@/aside-part"
import { Elapsed } from "@/elapsed"
import { api } from "@/lib/coding"
import { firstLine, plain } from "@/lib/plain"
import { nested, type StepAt, taskOf } from "@/lib/steps"
import { Why } from "@/models"
import { m } from "@/paraglide/messages"
import { type CodingTask, CodingStep_Kind as Kind } from "@rpc/letterati/v1/coding_agents_pb"
import { Button } from "@/ui/button"
import { Tooltip, TooltipContent, TooltipTrigger } from "@/ui/tooltip"

/** What goes on beside the turns of the coding agent in a room, or after them. Each
 * command leads to where it was begun and each subagent to its page, and what can be ended by itself has a button for that. */
export function Tasks({
  room,
  tasks,
  toStep,
  toAgent,
}: {
  room: string
  tasks: CodingTask[]
  toStep(place: StepAt): void
  /** Opens the page of a subagent. */
  toAgent(place: StepAt): void
}) {
  const end = useMutation({
    mutationFn: (stepIds: bigint[]) => api.endCodingTasks({ roomId: room, stepIds }),
  })
  if (tasks.length === 0) return null
  const open = tasks.filter((t) => t.canEnd && !t.ending)
  const several = tasks.filter((t) => t.canEnd).length > 1
  return (
    <Part
      title={m.tasks_title({ count: tasks.length })}
      beside={
        several && (
          <Button
            variant="ghost"
            size="sm"
            className={cn("-my-1.5 -mr-2 text-muted-foreground", tall)}
            disabled={end.isPending || open.length === 0}
            onClick={() => end.mutate(open.map((t) => t.step!.id))}
          >
            {m.tasks_stop_all()}
          </Button>
        )
      }
    >
      <ul className="-mx-2 grid grid-cols-[minmax(0,1fr)]">
        {nested(tasks).map(({ task, depth }) => (
          <li
            key={task.step!.id}
            // Those far down can still be read in a narrow pane.
            style={{ paddingLeft: `${Math.min(depth, 3)}rem` }}
          >
            <Row
              task={task}
              under={depth > 0}
              to={task.step!.kind === Kind.AGENT ? toAgent : toStep}
              busy={task.ending || (end.isPending && end.variables.includes(task.step!.id))}
              end={() => end.mutate([task.step!.id])}
            />
          </li>
        ))}
      </ul>
      {end.error && <Why reason={{ text: m.models_failed() }} />}
    </Part>
  )
}

function Row({
  task: { step, turnId, by, canEnd, resisted },
  under,
  busy,
  to,
  end,
}: {
  task: CodingTask
  /** It stands under the one that began it. */
  under: boolean
  busy: boolean
  to(place: StepAt): void
  end(): void
}) {
  const { id, kind, command, startedAt } = step!
  const agent = kind === Kind.AGENT
  const sort = agent ? m.task_agent() : m.task_command()
  const what = agent ? taskOf(step!) : firstLine(command) || sort
  return (
    <div className="flex min-w-0 items-center">
      <StepRow
        icon={agent ? Bot : SquareTerminal}
        what={what}
        code={!agent}
        onClick={() => to({ turnId, stepId: id })}
      >
        {sort}
        {startedAt && (
          <>
            {" · "}
            <Elapsed from={timestampMs(startedAt)} />
          </>
        )}
        {by && !under && ` · ${m.task_by({ name: plain(by) })}`}
        {busy
          ? ` · ${m.task_stopping()}`
          : resisted && <span className="text-stuck"> · {m.task_resisted()}</span>}
      </StepRow>
      {canEnd && (
        <Tooltip>
          <TooltipTrigger
            render={
              <Button
                variant="ghost"
                size="icon"
                aria-label={m.task_stop_name({ name: what })}
                disabled={busy}
                className="text-muted-foreground max-md:size-11 pointer-coarse:size-11"
                onClick={end}
              />
            }
          >
            <CircleStop />
          </TooltipTrigger>
          <TooltipContent>{m.task_stop()}</TooltipContent>
        </Tooltip>
      )}
    </div>
  )
}
