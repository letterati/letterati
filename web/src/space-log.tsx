import { timestampMs } from "@bufbuild/protobuf/wkt"
import { Seal } from "@letterati/react"
import { Link } from "@tanstack/react-router"
import { cn } from "cn"
import { ChevronRight } from "lucide-react"
import { type ReactNode, useState } from "react"

import { Block } from "@/code"
import { Column } from "@/columns"
import { Elapsed, span } from "@/elapsed"
import { portraitOf } from "@/lib/portrait"
import { languageOf } from "@/lib/script"
import { outcome, useEntry, useLog } from "@/lib/space-log"
import { when } from "@/lib/when"
import { Actions } from "@/models"
import { pressable } from "@/page"
import { m } from "@/paraglide/messages"
import { ReadFailed } from "@/read-failed"
import type { Agent } from "@rpc/letterati/v1/agents_pb"
import {
  type Space,
  type SpaceAction,
  SpaceAction_Kind as Kind,
  SpaceAction_State as State,
  SpaceState,
} from "@rpc/letterati/v1/spaces_pb"
import { Button } from "@/ui/button"
import { ToggleGroup, ToggleGroupItem } from "@/ui/toggle-group"

/** Stands for no agent in particular; no id is like it. */
const all = "all"

/** What agents did in a Space, to look at. Commands and what they print are
 * the words of strangers, and are shown as text alone. */
export function LogPart({ space, agents }: { space: Space; agents: Agent[] }) {
  const [whose, setWhose] = useState<string>()
  const {
    data,
    error,
    refetch,
    hasNextPage,
    isFetchingNextPage,
    isFetchNextPageError,
    fetchNextPage,
  } = useLog(space.id, whose)
  const did = data?.pages[0]?.agentIds ?? []
  const actors = agents.filter((a) => did.includes(a.id))
  const actions = data?.pages.flatMap((p) => p.actions) ?? []
  return (
    <Column
      place={2}
      label={m.space_log()}
      head={
        <div className="flex min-h-13 flex-wrap items-center justify-between gap-x-4 gap-y-2 max-lg:pb-3 lg:px-4.5 lg:py-2">
          <h2 className="ui-strong">{m.space_log()}</h2>
          {actors.length > 1 && (
            <ToggleGroup
              aria-label={m.space_log_whose()}
              variant="outline"
              className="max-w-full flex-wrap"
              value={[whose ?? all]}
              // Pressing the chosen one again would leave none.
              onValueChange={([next]) => next && setWhose(next === all ? undefined : next)}
            >
              <ToggleGroupItem value={all} className="max-md:h-11">
                {m.space_log_all()}
              </ToggleGroupItem>
              {actors.map(({ id, name }) => (
                <ToggleGroupItem key={id} value={id} className="max-w-full max-md:h-11">
                  <span className="truncate">{name}</span>
                </ToggleGroupItem>
              ))}
            </ToggleGroup>
          )}
        </div>
      }
    >
      {error && !data && (
        <div className="lg:p-4.5">
          <ReadFailed again={refetch} />
        </div>
      )}
      {data && actions.length === 0 && (
        <p className="ui text-muted-foreground lg:px-4.5 lg:py-3">{m.space_log_none()}</p>
      )}
      {actions.length > 0 && (
        <div className="max-lg:border max-lg:bg-card lg:border-b">
          {actions.map((action) => (
            <Entry
              key={action.id}
              action={action}
              agent={agents.find((a) => a.id === action.agentId)}
              connected={space.state === SpaceState.CONNECTED}
            />
          ))}
        </div>
      )}
      {(isFetchNextPageError || hasNextPage) && (
        <div className="grid gap-3 max-lg:pt-3 lg:p-4.5">
          {isFetchNextPageError && <p className="ui text-stuck">{m.models_failed()}</p>}
          {hasNextPage && (
            <Actions>
              <Button
                variant="outline"
                className="max-md:h-11"
                disabled={isFetchingNextPage}
                onClick={() => void fetchNextPage()}
              >
                {m.space_log_more()}
              </Button>
            </Actions>
          )}
        </div>
      )}
    </Column>
  )
}

interface Shown {
  action: SpaceAction
  agent?: Agent
  connected: boolean
}

function Entry({ action, agent, connected }: Shown) {
  const [open, setOpen] = useState(false)
  const { kind, text, startedAt } = action
  const how = outcome(action, connected)
  return (
    <div className="border-t first:border-t-0">
      <button
        type="button"
        aria-expanded={open}
        onClick={() => setOpen(!open)}
        className={cn(
          pressable,
          "ui flex min-h-11 w-full items-center gap-x-3 px-4.5 py-1.5 text-left max-md:flex-wrap max-md:py-2.5",
        )}
      >
        <ChevronRight
          className={cn("size-4 shrink-0 text-muted-foreground", open && "rotate-90")}
        />
        {agent && (
          <span className="flex max-w-32 shrink-0 items-center gap-2 max-md:max-w-[calc(100%-1.75rem)]">
            <Seal {...portraitOf(agent)} size={24} />
            <span className="truncate">{agent.name}</span>
          </span>
        )}
        <span className="min-w-0 flex-1 truncate max-md:order-last max-md:basis-full max-md:pl-7">
          {kind === Kind.COMMAND ? <code className="code">{text}</code> : <File {...action} />}
        </span>
        <span className="label flex shrink-0 gap-x-3 text-muted-foreground max-md:ml-auto">
          {how && <span>{how}</span>}
          {startedAt && <span className="tabular-nums">{when(timestampMs(startedAt))}</span>}
        </span>
      </button>
      {open && <Details action={action} agent={agent} connected={connected} />}
    </div>
  )
}

const File = ({ kind, text: path }: SpaceAction) =>
  kind === Kind.CREATE ? m.space_log_create({ path }) : m.space_log_change({ path })

/** The rest of an entry, which is not read before it is opened. */
function Details({ action: { id }, agent, connected }: Shown) {
  const { data, error, refetch } = useEntry(id)
  if (error && !data) return <ReadFailed className="border-t px-4.5 py-3.5" again={refetch} />
  if (!data?.action) return null
  const { action, textCut, directory, input, reason, roomId, roomTopic } = data
  const { kind, state, exitCode, startedAt, endedAt, text } = action
  const command = kind === Kind.COMMAND
  const began = startedAt ? timestampMs(startedAt) : 0
  const ended = endedAt && timestampMs(endedAt)
  const link = "text-primary underline underline-offset-3 max-md:block max-md:py-3"
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-4 border-t px-4.5 py-3.5 md:pl-11.5">
      <Block
        title={command ? m.space_log_command() : m.space_log_file()}
        code={text}
        language={command ? languageOf(text) : undefined}
      >
        {textCut && m.space_log_cut()}
      </Block>
      <dl className="ui grid grid-cols-[auto_minmax(0,1fr)] items-baseline gap-x-4 gap-y-1.5">
        <Fact name={m.space_log_result()}>
          {outcome(action, connected) ??
            (command ? m.space_log_code({ code: exitCode }) : m.space_log_done())}
          {state === State.UNKNOWN && (
            <span className="block text-pretty text-muted-foreground">
              {m.space_log_unknown_text()}
            </span>
          )}
          {reason && <span className="block text-muted-foreground">{reason}</span>}
        </Fact>
        <Fact name={m.space_log_started()}>
          {when(began)}
          {state === State.RUNNING && connected && (
            <>
              {" · "}
              <Elapsed from={began} />
            </>
          )}
        </Fact>
        {ended !== undefined && command && state !== State.FAILED && (
          <Fact name={m.space_log_ended()}>
            {when(ended)} · {span(Math.floor((ended - began) / 1000))}
          </Fact>
        )}
        {directory && <Fact name={m.space_log_directory()}>{directory}</Fact>}
        {input && <Fact name={m.space_log_input()}>{m.space_log_input_given()}</Fact>}
        {agent && (
          <Fact name={m.space_log_from()}>
            {roomId ? (
              <Link to="/rooms/$roomId" params={{ roomId }} className={link}>
                {roomTopic}
              </Link>
            ) : (
              <Link to="/agents/$agentId" params={{ agentId: agent.id }} className={link}>
                {m.space_log_alone({ name: agent.name })}
              </Link>
            )}
          </Fact>
        )}
      </dl>
      {command && (data.output || (state !== State.FAILED && state !== State.UNKNOWN)) && (
        <Output running={state === State.RUNNING} text={data.output} cut={data.outputCut} />
      )}
    </div>
  )
}

const Output = ({ running, text, cut }: { running: boolean; text: string; cut: boolean }) => (
  <Block title={m.space_log_output()} code={text} fromEnd>
    {running
      ? m.space_log_output_later()
      : text
        ? cut && m.space_log_output_cut()
        : cut
          ? m.space_log_output_gone()
          : m.space_log_output_none()}
  </Block>
)

const Fact = ({ name, children }: { name: string; children: ReactNode }) => (
  <>
    <dt className="text-muted-foreground">{name}</dt>
    <dd className="min-w-0 wrap-anywhere">{children}</dd>
  </>
)
