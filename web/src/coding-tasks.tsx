import { timestampMs } from "@bufbuild/protobuf/wkt"
import { useMutation } from "@tanstack/react-query"
import { cn } from "cn"
import { Bot, CircleStop, SquareTerminal } from "lucide-react"

import { Part, tall } from "@/aside-part"
import { Elapsed } from "@/elapsed"
import { api } from "@/lib/coding"
import { firstLine, plain } from "@/lib/plain"
import { nested, type StepAt } from "@/lib/steps"
import { Why } from "@/models"
import { m } from "@/paraglide/messages"
import { type CodingTask, CodingStep_Kind as Kind } from "@rpc/letterati/v1/coding_agents_pb"
import { Button } from "@/ui/button"
import { Tooltip, TooltipContent, TooltipTrigger } from "@/ui/tooltip"

/** What goes on beside the turns of the coding agent in a room, or after them. Each
 * leads to where it was begun, and what can be ended by itself has a button for that. */
export function Tasks({
  room,
  tasks,
  toStep,
}: {
  room: string
  tasks: CodingTask[]
  toStep(place: StepAt): void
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
              toStep={toStep}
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
  toStep,
  end,
}: {
  task: CodingTask
  /** It stands under the one that began it. */
  under: boolean
  busy: boolean
  toStep(place: StepAt): void
  end(): void
}) {
  const { id, kind, name, text, command, startedAt } = step!
  const agent = kind === Kind.AGENT
  const sort = agent ? m.task_agent() : m.task_command()
  const what = (agent ? plain(name) || firstLine(text) : firstLine(command)) || sort
  const Icon = agent ? Bot : SquareTerminal
  return (
    <div className="flex min-w-0 items-center">
      <button
        type="button"
        title={what}
        onClick={() => toStep({ turnId, stepId: id })}
        className="flex min-h-11 min-w-0 flex-1 items-center gap-2.5 px-2 text-left outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset"
      >
        <Icon className="size-4 shrink-0 text-muted-foreground" />
        <span className="grid min-w-0 flex-1">
          <span className={cn("truncate", agent ? "ui" : "code")}>{what}</span>
          <span className="caption truncate text-muted-foreground">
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
          </span>
        </span>
      </button>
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
